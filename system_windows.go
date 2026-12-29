package main

import (
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// shutDownPC asks Windows to turn off. Programs with unsaved work can still stop it, because /f
// isn't set. A delay in this command would set it.
func shutDownPC() error {
	return run("shutdown", "/s", "/t", "0")
}

func restartPC() error {
	return run("shutdown", "/r", "/t", "0")
}

var (
	lastInput = user32.NewProc("GetLastInputInfo")
	tickCount = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetTickCount")
)

// untouched is how long nobody used the mouse, the keyboard or a phone as one.
func untouched() time.Duration {
	info := struct{ size, at uint32 }{size: 8}
	if done, _, _ := lastInput.Call(uintptr(unsafe.Pointer(&info))); done == 0 {
		return 0
	}
	now, _, _ := tickCount.Call()
	return time.Duration(uint32(now)-info.at) * time.Millisecond // Also right when the counter starts again
}

func openPage(url string) error {
	if os.Getenv("HUB_DRY_RUN") != "" {
		log.Printf("Dry run: open %s", url)
		return nil
	}
	return run("rundll32", "url.dll,FileProtocolHandler", url)
}

// gameMode opens the Game Mode of Squircle Home, a desktop with big pictures for a controller. It is
// nil if that isn't installed.
func gameMode() func() error {
	program := filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs", "SquircleHome", "SquircleHome.exe")
	if _, err := os.Stat(program); err != nil {
		return nil
	}
	return func() error { return run(program, "--game") }
}

func run(name string, args ...string) error {
	if os.Getenv("HUB_DRY_RUN") != "" { // For the tests
		log.Printf("Dry run: %s %q", name, args)
		return nil
	}
	command := exec.Command(name, args...)
	command.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	return command.Run()
}
