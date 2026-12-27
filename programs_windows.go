package main

import (
	"errors"
	"log"
	"os"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	shellItemID     = windows.GUID{Data1: 0x43826d1e, Data2: 0xe718, Data3: 0x42ee, Data4: [8]byte{0xbc, 0x55, 0xa1, 0xe2, 0x61, 0xc3, 0x7b, 0xfe}}
	itemsHandler    = windows.GUID{Data1: 0x94f60519, Data2: 0x2850, Data3: 0x4924, Data4: [8]byte{0xaa, 0x5a, 0xd1, 0x5e, 0x84, 0x86, 0x80, 0x39}}
	enumItemsID     = windows.GUID{Data1: 0x70629033, Data2: 0xe363, Data3: 0x4a28, Data4: [8]byte{0xa5, 0x67, 0x0d, 0xb7, 0x80, 0x06, 0xe6, 0xd7}}
	allowForeground = user32.NewProc("AllowSetForegroundWindow")
)

const startMenu = `shell:AppsFolder`

// Programs are the desktop's apps and games first, then everything in the Start menu.
func (c *computer) Programs() []App {
	programs := c.Apps()
	more, err := startMenuPrograms()
	if err != nil {
		log.Printf("Start menu: %v", err)
	}
	return append(programs, more...)
}

func startMenuPrograms() (programs []App, err error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED); err == nil || err == syscall.Errno(1) {
		defer windows.CoUninitialize()
	}
	name, _ := windows.UTF16PtrFromString(startMenu)
	var folder *object
	if result, _, _ := shellItem.Call(uintptr(unsafe.Pointer(name)), 0, uintptr(unsafe.Pointer(&shellItemID)), uintptr(unsafe.Pointer(&folder))); int32(result) < 0 || folder == nil {
		return nil, errors.New("Windows doesn't show it")
	}
	defer folder.release()
	list, err := folder.get(3, 0, uintptr(unsafe.Pointer(&itemsHandler)), uintptr(unsafe.Pointer(&enumItemsID)))
	if err != nil {
		return nil, err
	}
	defer list.release()
	for {
		var item *object
		var count uint32
		if list.call(3, 1, uintptr(unsafe.Pointer(&item)), uintptr(unsafe.Pointer(&count))) != nil || count == 0 {
			return programs, nil
		}
		const shown, inFolder = 0, 0x80018001
		app := App{Name: item.text(shown), path: item.text(inFolder)}
		item.release()
		if isProgram(app.Name, app.path) {
			app.path = startMenu + `\` + app.path
			app.ID = hashOf(app.path)
			programs = append(programs, app)
		}
	}
}

// text is one of the names of a shell item.
func (o *object) text(kind uintptr) string {
	var letters *uint16
	if o.call(5, kind, uintptr(unsafe.Pointer(&letters))) != nil || letters == nil {
		return ""
	}
	defer windows.CoTaskMemFree(unsafe.Pointer(letters))
	return windows.UTF16PtrToString(letters)
}

// comeForward lets the next program that opens be in front: Windows only allows that to whoever got
// the last input, so the mouse is moved by nothing.
func comeForward(hands Hands) {
	if os.Getenv("HUB_DRY_RUN") != "" {
		return
	}
	hands.Move(0, 0)
	const anyone = 0xffffffff
	allowForeground.Call(anyone)
}
