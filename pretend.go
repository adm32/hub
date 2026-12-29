package main

import (
	"log"
	"time"
)

// pretend is a PC for the tests and for trying the hub without Windows.
type pretend struct{}

func (pretend) Stats(bool) Stats {
	return Stats{CPU: 12, MemoryUsed: 8 << 30, MemoryTotal: 16 << 30, Drives: []Drive{}}
}
func (pretend) Apps() []App                      { return []App{} }
func (pretend) Programs() []App                  { return []App{{ID: "1", Name: "Calculator", path: "calculator"}} }
func (pretend) Running([]App) ([]string, string) { return []string{}, "" }
func (pretend) Icon(App) ([]byte, bool)          { return nil, false }
func (pretend) Wallpaper() []byte                { return nil }
func (pretend) Open(App) error                   { return nil }

// pretendHands do nothing.
type pretendHands struct{}

func (pretendHands) Move(int, int) error      { return nil }
func (pretendHands) Button(int, bool) error   { return nil }
func (pretendHands) Wheel(int, int) error     { return nil }
func (pretendHands) Key(string, bool) error   { return nil }
func (pretendHands) Type(string) error        { return nil }
func (pretendHands) Front() Window            { return Window{} }
func (pretendHands) Windows() []Window        { return nil }
func (pretendHands) Close(string, bool) error { return nil }

// pretendPlayer has a film that can be paused.
type pretendPlayer struct{ state PlayerState }

func (p *pretendPlayer) State() PlayerState {
	if p.state.Status == 0 {
		p.state = PlayerState{Status: playerPlaying, Volume: 0.5, Title: "A Film"}
	}
	return p.state
}

func (p *pretendPlayer) Do(command, app string) error {
	log.Printf("Dry run: player %s %q", command, app)
	switch command {
	case "play":
		p.state.Status = playerPlaying
	case "pause", "stop":
		p.state.Status = playerPaused
	}
	return nil
}

func (p *pretendPlayer) Skip(by time.Duration, app string) error {
	log.Printf("Dry run: player skip %v %q", by, app)
	return nil
}

func (p *pretendPlayer) SetVolume(volume float32) error { p.state.Volume = volume; return nil }
func (p *pretendPlayer) SetMuted(muted bool) error      { p.state.Muted = muted; return nil }
