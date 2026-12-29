package main

import (
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	sendInput    = user32.NewProc("SendInput")
	mapKey       = user32.NewProc("MapVirtualKeyW")
	postMessage  = user32.NewProc("PostMessageW")
	windowText   = user32.NewProc("GetWindowTextW")
	getAncestor  = user32.NewProc("GetAncestor")
	monitorOf    = user32.NewProc("MonitorFromWindow")
	monitorInfo  = user32.NewProc("GetMonitorInfoW")
	windowRect   = user32.NewProc("GetWindowRect")
	windowValue  = user32.NewProc("GetWindowLongPtrW")
	windowOwner  = user32.NewProc("GetWindow")
	windowState  = windows.NewLazySystemDLL("dwmapi.dll").NewProc("DwmGetWindowAttribute")
	errProtected = errors.New("Windows is showing something that only the PC's own mouse can use")
)

// These have the size of Windows' INPUT, 40 bytes.
type mouseInput struct {
	kind              uint32
	_                 uint32
	dx, dy            int32
	data, flags, time uint32
	_                 uint32
	extra             uintptr
}

type keyInput struct {
	kind        uint32 // 1
	_           uint32
	key, scan   uint16
	flags, time uint32
	_           uint32
	extra       uintptr
	_           [8]byte
}

const (
	keyExtended = 1
	keyUp       = 2
	keyUnicode  = 4
)

// keys are the ones a phone can press. Letters and digits are added below.
var keys = map[string]uint16{
	"win": 0x5B, "ctrl": 0xA2, "alt": 0xA4, "shift": 0xA0,
	"esc": 0x1B, "tab": 0x09, "enter": 0x0D, "backspace": 0x08, "delete": 0x2E, "space": 0x20, "insert": 0x2D,
	"left": 0x25, "up": 0x26, "right": 0x27, "down": 0x28, "home": 0x24, "end": 0x23, "pageup": 0x21, "pagedown": 0x22,
	"printscreen": 0x2C, "menu": 0x5D, "plus": 0xBB, "minus": 0xBD,
	"mute": 0xAD, "volumedown": 0xAE, "volumeup": 0xAF, "next": 0xB0, "previous": 0xB1, "play": 0xB3,
	"back": 0xA6, "forward": 0xA7,
}

func init() {
	for c := '0'; c <= '9'; c++ {
		keys[string(c)] = uint16(c)
	}
	for c := 'a'; c <= 'z'; c++ {
		keys[string(c)] = uint16(c - 'a' + 'A')
	}
	for i := range 12 {
		keys[fmt.Sprint("f", i+1)] = uint16(0x70 + i)
	}
}

func extended(key uint16) bool {
	switch key {
	case 0x5B, 0x5D, 0x2E, 0x2D, 0x25, 0x26, 0x27, 0x28, 0x24, 0x23, 0x21, 0x22, 0x2C:
		return true
	}
	return key >= 0xA6 && key <= 0xB7
}

type hands struct{ dry bool }

func newHands() Hands { return hands{os.Getenv("HUB_DRY_RUN") != ""} }

func (h hands) send(first unsafe.Pointer, count int) error {
	if h.dry || count == 0 {
		return nil
	}
	if sent, _, _ := sendInput.Call(uintptr(count), uintptr(first), unsafe.Sizeof(mouseInput{})); int(sent) != count {
		return errProtected
	}
	return nil
}

func (h hands) mouse(dx, dy int, data int32, flags uint32) error {
	if h.dry {
		log.Printf("Dry run: mouse %d %d %d %#x", dx, dy, data, flags)
	}
	return h.send(unsafe.Pointer(&mouseInput{dx: int32(dx), dy: int32(dy), data: uint32(data), flags: flags}), 1)
}

func (h hands) Move(dx, dy int) error { return h.mouse(dx, dy, 0, 0x0001) }

func (h hands) Button(button int, down bool) error {
	flags := [...]uint32{0x0002, 0x0008, 0x0020}[button]
	if !down {
		flags <<= 1
	}
	return h.mouse(0, 0, 0, flags)
}

func (h hands) Wheel(x, y int) (err error) {
	if y != 0 {
		err = h.mouse(0, 0, int32(y), 0x0800)
	}
	if x != 0 && err == nil {
		err = h.mouse(0, 0, int32(x), 0x1000)
	}
	return err
}

func (h hands) Key(name string, down bool) error {
	key, ok := keys[name]
	if !ok {
		return errors.New("this PC doesn't know that key")
	}
	if h.dry {
		log.Printf("Dry run: key %s %v", name, down)
	}
	scan, _, _ := mapKey.Call(uintptr(key), 0) // Games look at this instead of the key
	input := keyInput{kind: 1, key: key, scan: uint16(scan)}
	if extended(key) {
		input.flags |= keyExtended
	}
	if !down {
		input.flags |= keyUp
	}
	return h.send(unsafe.Pointer(&input), 1)
}

// Type works for every letter, whatever the keyboard layout is.
func (h hands) Type(text string) error {
	if h.dry {
		log.Printf("Dry run: type %q", text)
	}
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	for i, line := range lines {
		if i > 0 {
			if err := press(h, []string{"enter"}); err != nil {
				return err
			}
		}
		var inputs []keyInput
		for _, unit := range utf16.Encode([]rune(line)) {
			if unit < 32 {
				continue
			}
			inputs = append(inputs, keyInput{kind: 1, scan: unit, flags: keyUnicode}, keyInput{kind: 1, scan: unit, flags: keyUnicode | keyUp})
		}
		if len(inputs) > 0 {
			if err := h.send(unsafe.Pointer(&inputs[0]), len(inputs)); err != nil {
				return err
			}
		}
	}
	return nil
}

// notClosable are parts of Windows and the desktop.
var notClosable = map[string]bool{"explorer.exe": true, "squirclehome.exe": true, "searchhost.exe": true, "startmenuexperiencehost.exe": true,
	"shellexperiencehost.exe": true, "lockapp.exe": true, "logonui.exe": true, "textinputhost.exe": true, "hub.exe": true}

func (hands) Front() Window {
	window := windows.GetForegroundWindow()
	if window == 0 {
		return Window{}
	}
	const root = 3 // With its owners, so a dialog closes the program it belongs to
	if top, _, _ := getAncestor.Call(uintptr(window), root); top != 0 {
		window = windows.HWND(top)
	}
	if found := look(window); found.ID != "" {
		found.full = fillsScreen(window)
		return found
	}
	return Window{Name: "Desktop"}
}

// look returns an empty window for parts of Windows and the desktop.
func look(window windows.HWND) Window {
	var process uint32
	windows.GetWindowThreadProcessId(window, &process)
	path := processPath(process)
	title := make([]uint16, 200)
	windowText.Call(uintptr(window), uintptr(unsafe.Pointer(&title[0])), uintptr(len(title)))
	name := strings.TrimSpace(windows.UTF16ToString(title))
	class := make([]uint16, 64)
	windows.GetClassName(window, &class[0], int32(len(class)))
	if name == "" {
		name = strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	}
	program := strings.ToLower(filepath.Base(path))
	if process == 0 || notClosable[program] && windows.UTF16ToString(class) != "CabinetWClass" { // Folders can be closed
		return Window{}
	}
	return Window{ID: fmt.Sprintf("%x-%x", uintptr(window), process), Name: name, program: strings.TrimSuffix(program, ".exe")}
}

var (
	looking  sync.Mutex
	seen     []windows.HWND
	seeOne   = syscall.NewCallback(func(window windows.HWND, _ uintptr) uintptr { seen = append(seen, window); return 1 })
	allOfThe = user32.NewProc("EnumWindows")
)

// Windows returns the ones that are on the taskbar, the front first.
func (hands) Windows() []Window {
	looking.Lock()
	seen = nil
	allOfThe.Call(seeOne, 0)
	all := seen
	looking.Unlock()
	var open []Window
	for _, window := range all {
		const owner, extended, tool, onTaskbar, cloaked = 4, ^uintptr(19), 0x80, 0x40000, 14
		style, _, _ := windowValue.Call(uintptr(window), extended)
		owned, _, _ := windowOwner.Call(uintptr(window), owner)
		if !windows.IsWindowVisible(window) || style&tool != 0 || owned != 0 && style&onTaskbar == 0 {
			continue
		}
		var hidden uint32 // Windows keeps some apps ready like this, and the ones of other desktops
		windowState.Call(uintptr(window), cloaked, uintptr(unsafe.Pointer(&hidden)), 4)
		if hidden != 0 {
			continue
		}
		if found := look(window); found.ID != "" {
			open = append(open, found)
		}
	}
	return open
}

func fillsScreen(window windows.HWND) bool {
	const nearest = 2
	monitor, _, _ := monitorOf.Call(uintptr(window), nearest)
	info := struct {
		size         uint32
		screen, work windows.Rect
		flags        uint32
	}{size: 40}
	var place windows.Rect
	known, _, _ := monitorInfo.Call(monitor, uintptr(unsafe.Pointer(&info)))
	found, _, _ := windowRect.Call(uintptr(window), uintptr(unsafe.Pointer(&place)))
	return known != 0 && found != 0 && place == info.screen
}

func (h hands) Close(id string, force bool) error {
	var window uintptr
	var process uint32
	if n, _ := fmt.Sscanf(id, "%x-%x", &window, &process); n != 2 {
		return errors.New("that window isn't there anymore")
	}
	var now uint32
	windows.GetWindowThreadProcessId(windows.HWND(window), &now)
	if now == 0 || now != process || notClosable[strings.ToLower(filepath.Base(processPath(process)))] && force {
		return errors.New("that window isn't there anymore")
	}
	if h.dry {
		return nil
	}
	if !force { // The same as the X of the window: it can still ask to save
		const wmSysCommand, scClose = 0x112, 0xF060
		if done, _, err := postMessage.Call(window, wmSysCommand, scClose, 0); done == 0 {
			if err == syscall.ERROR_ACCESS_DENIED {
				return errors.New("this program runs as administrator, so only the PC's own mouse can close it")
			}
			return errors.New("it can't be closed from here")
		}
		return nil
	}
	handle, err := windows.OpenProcess(windows.PROCESS_TERMINATE, false, process)
	if err != nil {
		return errors.New("Windows doesn't allow ending this one")
	}
	defer windows.CloseHandle(handle)
	if windows.TerminateProcess(handle, 1) != nil {
		return errors.New("Windows doesn't allow ending this one")
	}
	return nil
}
