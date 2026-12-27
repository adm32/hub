package main

import (
	"testing"
	"time"
)

// Only looks: nothing starts, stops or gets louder.
func TestPlayer(t *testing.T) {
	p := newPlayer(nil).(*player)
	for range 3 {
		start := time.Now()
		state := p.State()
		t.Logf("%+v in %v", state, time.Since(start))
		if state.Status < playerIdle || state.Status > playerPaused || state.Volume < 0 || state.Volume > 1 {
			t.Error("makes no sense")
		}
	}
	p.run(func() error {
		sessions, err := p.sessions()
		for _, s := range sessions {
			t.Log(s.id, s.status)
		}
		releaseAll(sessions)
		return err
	})
	if err := p.Do("pause", "a program that nobody has"); err != errNothingPlays {
		t.Error(err)
	}
	t.Logf("skipping without a player: %v", p.Skip(time.Second, "a program that nobody has"))
}
