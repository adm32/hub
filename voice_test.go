package main

import (
	"math"
	"testing"
	"time"
)

type appsOnly struct {
	PC
	apps   []App
	opened string
}

func (a *appsOnly) Programs() []App { return a.apps }
func (a *appsOnly) Open(app App) error {
	a.opened = app.Name
	return nil
}

func TestOpenByVoice(t *testing.T) {
	pc := &appsOnly{apps: []App{{ID: "1", Name: "Spotify"}, {ID: "2", Name: "Euro Truck Simulator 2"}, {ID: "3", Name: "Visual Studio Code"}, {ID: "4", Name: "Visual Studio 2026"}}}
	address := ""
	open := voiceServices(pc, &pretendPlayer{}, pretendHands{}, func(a string) error { address = a; return nil }, func() {}, nil)[0].Run
	for _, test := range []struct{ name, search, app, address string }{
		{"spotify", "", "Spotify", ""},
		{"Euro Truck", "", "Euro Truck Simulator 2", ""},
		{"visual studio code", "", "Visual Studio Code", ""},
		{"", "", "", ""},
		{"YouTube", "", "", "https://www.youtube.com/"},
		{"YouTube", "lo-fi & chill 100%", "", "https://www.youtube.com/results?search_query=lo-fi%20%26%20chill%20100%25"},
		{"Spotify", "Azahriah", "", "spotify:search:Azahriah"},
		{"HBO Max", "Dűne", "", "https://play.hbomax.com/"},
		{`C:\Windows\System32\cmd.exe`, "", "", ""},
		{"https://example.com", "x", "", ""},
	} {
		pc.opened, address = "", ""
		message, err := open([]string{test.name, test.search})
		if pc.opened != test.app || address != test.address || (err != nil) != (test.app+test.address == "") {
			t.Errorf("%q %q opened %q %q: %s %v", test.name, test.search, pc.opened, address, message, err)
		}
	}
	pc.opened, address = "", ""
	if _, err := open([]string{"Visual Studio", ""}); err == nil || pc.opened != "" || err.Error() != "choose one of these names: Visual Studio Code, Visual Studio 2026" {
		t.Error(pc.opened, err)
	}
	for id, want := range map[string]bool{"Chrome": true, `{6D80}\WinRAR\Rar.txt`: false, "https://x.y": false, `C:\x\unins000.exe`: false, "Microsoft.Paint_8wekyb3d8bbwe!App": true, "steam://rungameid/284160": true} {
		if isProgram("Name", id) != want {
			t.Error(id)
		}
	}
}

func TestControl(t *testing.T) {
	p := &pretendPlayer{}
	p.State()
	for _, test := range []struct {
		command string
		status  playerStatus
		works   bool
	}{{"pause", playerPaused, true}, {"toggle", playerPlaying, true}, {"Toggle ", playerPaused, true}, {"play", playerPlaying, true},
		{"+30", playerPlaying, true}, {"-10", playerPlaying, true}, {"0", playerPlaying, false}, {"99999999", playerPlaying, false}, {"explode", playerPlaying, false}, {"next", playerPlaying, true}} {
		if _, err := control(p, test.command, ""); (err == nil) != test.works || p.state.Status != test.status {
			t.Errorf("%q: %v, %+v", test.command, err, p.state)
		}
	}
	p.state.Volume = 0.98
	control(p, "volume_up", "")
	if p.state.Volume != 1 {
		t.Error("too loud", p.state.Volume)
	}
}

// closedPlayer has nothing to play until its program was asked for a few times.
type closedPlayer struct {
	pretendPlayer
	asked, ready int
}

func (p *closedPlayer) Do(command, app string) error {
	if p.asked++; p.asked < p.ready {
		return errNothingPlays
	}
	return p.pretendPlayer.Do(command, app)
}

func TestPlayOpensTheProgram(t *testing.T) {
	playerLooks = time.Millisecond
	pc := &appsOnly{apps: []App{{ID: "1", Name: "Spotify"}}}
	for _, test := range []struct {
		command, app, opened string
		ready                int
		works                bool
	}{
		{"play", "Spotify", "Spotify", 4, true},
		{"play", "Spotify", "", 1, true},
		{"play", "Spotify", "Spotify", 1000, false},
		{"play", "", "", 4, false},
		{"pause", "Spotify", "", 4, false},
		{"play", "Winamp", "", 4, false},
	} {
		pc.opened = ""
		p := &closedPlayer{ready: test.ready}
		_, err := voiceServices(pc, p, pretendHands{}, nil, func() {}, nil)[1].Run([]string{test.command, test.app})
		if pc.opened != test.opened || (err == nil) != test.works {
			t.Errorf("%+v: opened %q, %v", test, pc.opened, err)
		}
	}
}

func TestPlayerMessages(t *testing.T) {
	p := &pretendPlayer{}
	p.State()
	var asked [][]string
	d := &Device{Player: p, Services: []Service{{"open", []string{"name", "search"}, func(args []string) (string, error) { asked = append(asked, args); return "", nil }}}}
	d.play(fields{}.fixed(1, keyOf(playerID)).number(2, 1).number(3, 1))
	if p.state.Status != playerPaused {
		t.Error("didn't pause")
	}
	d.play(fields{}.fixed(1, keyOf(playerID)).number(2, 1)) // Play is 0, so it isn't sent
	if p.state.Status != playerPlaying {
		t.Error("didn't play")
	}
	d.play(fields{}.fixed(1, keyOf(playerID)).number(4, 1).fixed(5, math.Float32bits(0.25)))
	if p.state.Volume != 0.25 || p.state.Status != playerPlaying {
		t.Errorf("%+v", p.state)
	}
	d.play(fields{}.fixed(1, 5).number(2, 1).number(3, 1))
	d.play([]byte{0x0d, 1})
	if p.state.Status != playerPlaying {
		t.Error("listened to something else")
	}
	d.serve(nil, fields{}.fixed(1, keyOf("open")).text(2, string(fields{}.text(4, "Spotify"))).text(2, ""))
	d.serve(nil, fields{}.fixed(1, keyOf("open")).text(2, string(fields{}.text(4, "Spotify"))))
	if len(asked) != 1 || asked[0][0] != "Spotify" || asked[0][1] != "" {
		t.Error(asked)
	}
}
