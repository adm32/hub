package main

import (
	"testing"
	"unsafe"
)

func TestInput(t *testing.T) {
	if unsafe.Sizeof(mouseInput{}) != 40 || unsafe.Sizeof(keyInput{}) != 40 {
		t.Fatal("Windows expects 40 bytes")
	}
	t.Setenv("HUB_DRY_RUN", "1")
	h := newHands()
	if h.Move(1, 1) != nil || h.Type("ő\n😀") != nil || h.Key("win", true) != nil || h.Key("explode", true) == nil {
		t.Error("wrong answer")
	}
	for _, id := range []string{"", "x", "1-2", "0-0"} {
		if h.Close(id, true) == nil {
			t.Error("closed", id)
		}
	}
	t.Logf("%+v", h.Front())
	for _, window := range h.Windows() {
		if window.ID == "" || window.program == "" {
			t.Errorf("%+v", window)
		}
	}
}
