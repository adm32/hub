package main

import (
	"log"
	"os"
	"os/exec"
	"syscall"
)

// shutDownPC asks Windows to turn off. Programs with unsaved work can still stop it, because /f
// isn't set. A delay in this command would set it.
func shutDownPC() error {
	return run("shutdown", "/s", "/t", "0")
}

func openPage(url string) error {
	return run("rundll32", "url.dll,FileProtocolHandler", url)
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
