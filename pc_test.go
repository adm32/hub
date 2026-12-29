package main

import (
	"testing"
	"time"
)

func TestShutDownAndCancel(t *testing.T) {
	calls := make(chan bool, 5)
	restarts := make(chan bool, 5)
	pc := pcModule(50*time.Millisecond, func() error { calls <- true; return nil }, func() error { restarts <- true; return nil })
	start, cancel, restart := pc.Actions[0].Run, pc.Actions[1].Run, pc.Actions[2].Run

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
	start()
	restart() // The last wish counts
	time.Sleep(150 * time.Millisecond)
	if len(calls) != 1 || len(restarts) != 1 {
		t.Fatalf("shut down %d times, restarted %d times", len(calls), len(restarts))
	}
	restart()
	cancel()
	time.Sleep(150 * time.Millisecond)
	if len(restarts) != 1 {
		t.Fatal("restarted although it was canceled")
	}
}
