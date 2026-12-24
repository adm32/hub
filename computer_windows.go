package main

import (
	"bytes"
	"errors"
	"image"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

var (
	kernel32  = windows.NewLazySystemDLL("kernel32.dll")
	shell32   = windows.NewLazySystemDLL("shell32.dll")
	gdi32     = windows.NewLazySystemDLL("gdi32.dll")
	user32    = windows.NewLazySystemDLL("user32.dll")
	sysTimes  = kernel32.NewProc("GetSystemTimes")
	memStatus = kernel32.NewProc("GlobalMemoryStatusEx")
	shellItem = shell32.NewProc("SHCreateItemFromParsingName")
	getDIBits = gdi32.NewProc("GetDIBits")
	delObject = gdi32.NewProc("DeleteObject")
	getDC     = user32.NewProc("GetDC")
	releaseDC = user32.NewProc("ReleaseDC")
)

type computer struct{ idle, total uint64 }

func newComputer() PC { return &computer{} }

func (c *computer) Stats(detailed bool) Stats {
	s := Stats{Drives: []Drive{}, Uptime: int64(windows.DurationSinceBoot() / time.Second)}
	var idle, kernel, user windows.Filetime
	sysTimes.Call(uintptr(unsafe.Pointer(&idle)), uintptr(unsafe.Pointer(&kernel)), uintptr(unsafe.Pointer(&user)))
	ticks := func(t windows.Filetime) uint64 { return uint64(t.HighDateTime)<<32 | uint64(t.LowDateTime) }
	idleNow, total := ticks(idle), ticks(kernel)+ticks(user) // The kernel's time includes idle
	if c.total != 0 && total > c.total {
		s.CPU = max(0, 100*(1-float64(idleNow-c.idle)/float64(total-c.total)))
	}
	c.idle, c.total = idleNow, total

	memory := struct {
		size, load                                      uint32
		total, free, pageTotal, pageFree, vTotal, vFree uint64
		extended                                        uint64
	}{}
	memory.size = uint32(unsafe.Sizeof(memory))
	memStatus.Call(uintptr(unsafe.Pointer(&memory)))
	s.MemoryTotal, s.MemoryUsed = memory.total, memory.total-memory.free

	drives, _ := windows.GetLogicalDrives()
	for i := range 26 {
		root := string(rune('A'+i)) + `:\`
		path, _ := windows.UTF16PtrFromString(root)
		if drives&(1<<i) == 0 || windows.GetDriveType(path) != windows.DRIVE_FIXED {
			continue
		}
		var free, size uint64
		if windows.GetDiskFreeSpaceEx(path, nil, &size, &free) == nil && size > 0 {
			s.Drives = append(s.Drives, Drive{root[:2], size - free, size})
		}
	}
	if detailed {
		s.GPU, s.Tailnet = graphics(), tailnet()
	}
	return s
}

func output(name string, args ...string) []byte {
	command := exec.Command(name, args...)
	command.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	timer := time.AfterFunc(5*time.Second, func() {
		if command.Process != nil {
			command.Process.Kill()
		}
	})
	defer timer.Stop()
	content, _ := command.Output()
	return content
}

func graphics() *GPU {
	system, _ := windows.GetSystemDirectory()
	return parseGraphics(string(output(filepath.Join(system, "nvidia-smi.exe"),
		"--query-gpu=name,utilization.gpu,temperature.gpu,power.draw,memory.used,memory.total", "--format=csv,noheader,nounits")))
}

func tailnet() []Peer {
	return parseTailnet(output(filepath.Join(os.Getenv("ProgramFiles"), "Tailscale", "tailscale.exe"), "status", "--json"))
}

func (c *computer) Apps() []App {
	p := places{Games: map[string]bool{}, Epic: filepath.Join(os.Getenv("ProgramData"), `Epic\EpicGamesLauncher\Data\Manifests`)}
	for _, id := range []*windows.KNOWNFOLDERID{windows.FOLDERID_Desktop, windows.FOLDERID_PublicDesktop} {
		if folder, err := windows.KnownFolderPath(id, 0); err == nil {
			p.Desktops = append(p.Desktops, folder)
		}
	}
	if key, err := registry.OpenKey(registry.CURRENT_USER, `Software\Valve\Steam`, registry.QUERY_VALUE); err == nil {
		folder, _, _ := key.GetStringValue("SteamPath")
		p.Steam = filepath.FromSlash(folder)
		key.Close()
	}
	const store = `System\GameConfigStore\Children`
	if key, err := registry.OpenKey(registry.CURRENT_USER, store, registry.ENUMERATE_SUB_KEYS); err == nil {
		names, _ := key.ReadSubKeyNames(-1)
		key.Close()
		for _, name := range names {
			if game, err := registry.OpenKey(registry.CURRENT_USER, store+`\`+name, registry.QUERY_VALUE); err == nil {
				path, _, _ := game.GetStringValue("MatchedExeFullPath")
				p.Games[strings.ToLower(path)] = true
				game.Close()
			}
		}
	}
	delete(p.Games, "")
	return findApps(p)
}

func processPath(id uint32) string {
	process, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, id)
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(process)
	path := make([]uint16, 1024)
	size := uint32(len(path))
	if windows.QueryFullProcessImageName(process, 0, &path[0], &size) != nil {
		return ""
	}
	return windows.UTF16ToString(path[:size])
}

func (c *computer) Running(apps []App) ([]string, string) {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return []string{}, ""
	}
	defer windows.CloseHandle(snapshot)
	var paths []string
	entry := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	for err = windows.Process32First(snapshot, &entry); err == nil; err = windows.Process32Next(snapshot, &entry) {
		if path := processPath(entry.ProcessID); path != "" {
			paths = append(paths, path)
		}
	}
	var front uint32
	windows.GetWindowThreadProcessId(windows.GetForegroundWindow(), &front)
	return runningApps(apps, paths, processPath(front))
}

func (c *computer) Open(app App) error {
	if os.Getenv("HUB_DRY_RUN") != "" {
		return nil
	}
	verb, _ := windows.UTF16PtrFromString("open")
	path, err := windows.UTF16PtrFromString(app.path)
	if err != nil {
		return err
	}
	return windows.ShellExecute(0, verb, path, nil, nil, windows.SW_SHOWNORMAL)
}

// Wallpaper is the picture behind the desktop, as Windows keeps it.
func (c *computer) Wallpaper() []byte {
	content, _ := os.ReadFile(filepath.Join(os.Getenv("APPDATA"), `Microsoft\Windows\Themes\TranscodedWallpaper`))
	if len(content) > 15<<20 {
		return nil
	}
	return content
}

func (c *computer) Icon(app App) ([]byte, bool) {
	path := app.path
	if strings.Contains(path, "://") {
		if path = biggestProgram(app.folder); path == "" {
			return nil, false
		}
	}
	icon, err := iconOf(path, 192)
	if err != nil {
		return nil, false
	}
	var content bytes.Buffer
	if png.Encode(&content, icon) != nil {
		return nil, false
	}
	return content.Bytes(), fillsSquare(icon)
}

// biggestProgram guesses a game's own program: the biggest one in its folder.
func biggestProgram(folder string) string {
	files, _ := filepath.Glob(filepath.Join(folder, "*.exe"))
	best, size := "", int64(0)
	for _, file := range files {
		if info, err := os.Stat(file); err == nil && info.Size() > size {
			best, size = file, info.Size()
		}
	}
	return best
}

// iconOf asks Windows for the icon it shows for a file.
func iconOf(path string, size int32) (*image.RGBA, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED); err == nil || err == syscall.Errno(1) {
		defer windows.CoUninitialize()
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	factoryID := windows.GUID{Data1: 0xbcc18b79, Data2: 0xba16, Data3: 0x442f, Data4: [8]byte{0x80, 0xc4, 0x8a, 0x59, 0xc3, 0x0c, 0x46, 0x3b}}
	var factory *struct{ methods *[4]uintptr } // IShellItemImageFactory
	if result, _, _ := shellItem.Call(uintptr(unsafe.Pointer(name)), 0, uintptr(unsafe.Pointer(&factoryID)), uintptr(unsafe.Pointer(&factory))); result != 0 || factory == nil {
		return nil, errors.New("no icon")
	}
	defer syscall.SyscallN(factory.methods[2], uintptr(unsafe.Pointer(factory)))
	const iconOnly = 4
	var bitmap uintptr
	if result, _, _ := syscall.SyscallN(factory.methods[3], uintptr(unsafe.Pointer(factory)), uintptr(size)|uintptr(size)<<32, iconOnly, uintptr(unsafe.Pointer(&bitmap))); result != 0 {
		return nil, errors.New("no icon picture")
	}
	defer delObject.Call(bitmap)

	header := struct {
		size          uint32
		width, height int32
		planes, bits  uint16
		rest          [6]uint32
	}{size: 40, width: size, height: -size, planes: 1, bits: 32}
	picture := image.NewRGBA(image.Rect(0, 0, int(size), int(size)))
	screen, _, _ := getDC.Call(0)
	defer releaseDC.Call(0, screen)
	if lines, _, _ := getDIBits.Call(screen, bitmap, 0, uintptr(size), uintptr(unsafe.Pointer(&picture.Pix[0])), uintptr(unsafe.Pointer(&header)), 0); lines == 0 {
		return nil, errors.New("no icon pixels")
	}
	for i := 0; i < len(picture.Pix); i += 4 {
		picture.Pix[i], picture.Pix[i+2] = picture.Pix[i+2], picture.Pix[i]
	}
	return picture, nil
}
