package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestComputer(t *testing.T) {
	pc := newComputer()
	pc.Stats(false)
	time.Sleep(300 * time.Millisecond)
	s := pc.Stats(true)
	t.Logf("%+v", s)
	if s.MemoryTotal < 1<<30 || s.MemoryUsed == 0 || s.MemoryUsed > s.MemoryTotal || len(s.Drives) == 0 || s.Uptime <= 0 || s.CPU < 0 || s.CPU > 100 {
		t.Error("wrong numbers")
	}
	self, _ := os.Executable()
	if running, _ := pc.Running([]App{{ID: "me", target: self}}); len(running) != 1 {
		t.Error("didn't find its own process")
	}
	apps, start := pc.Apps(), time.Now()
	programs := pc.Programs()
	t.Log(len(apps), "apps,", len(programs), "programs in", time.Since(start))
	if len(programs) < len(apps)+10 {
		t.Error("the Start menu is missing")
	}
	if _, err := findApp(programs, "Task Manager"); err != nil {
		t.Error(err)
	}
}

func TestIcon(t *testing.T) {
	icon, err := iconOf(filepath.Join(os.Getenv("SystemRoot"), "explorer.exe"), 192)
	if err != nil {
		t.Fatal(err)
	}
	colors := map[[3]uint8]bool{}
	clear := 0
	for i := 0; i < len(icon.Pix); i += 4 {
		colors[[3]uint8{icon.Pix[i], icon.Pix[i+1], icon.Pix[i+2]}] = true
		if icon.Pix[i+3] == 0 {
			clear++
		}
	}
	t.Log(len(colors), "colors,", clear, "clear pixels")
	if len(colors) < 20 || clear == 0 {
		t.Error("the icon looks empty")
	}
}
