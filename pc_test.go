package main

import (
	"testing"
	"time"
)

func TestShutDownAndCancel(t *testing.T) {
	calls := make(chan bool, 5)
	pc := pcModule(50*time.Millisecond, func() error { calls <- true; return nil })
	start, cancel := pc.Actions[0].Run, pc.Actions[1].Run

	if message := cancel(); message != "Nothing to cancel" {
		t.Error(message)
	}
	start()
	if message := cancel(); message != "Shutdown canceled" {
		t.Error(message)
	}
	time.Sleep(150 * time.Millisecond)
	if len(calls) != 0 {
		t.Fatal("shut down although it was canceled")
	}
	start()
	start() // Asking twice still shuts down once
	time.Sleep(150 * time.Millisecond)
	if len(calls) != 1 {
		t.Fatalf("shut down %d times", len(calls))
	}
}
