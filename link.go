package main

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Link sends how this PC is doing to the hub on the home server, and does what it answers. The PC
// always asks, so nothing here has to be reachable. Both directions are encrypted with a key that
// only the two know.
type Link struct {
	Name    string
	MAC     string
	Version string
	Modules []Module
	PC      PC

	mutex  sync.Mutex
	server string
	key    []byte
	status string
	change chan struct{}

	// What the desktop of this PC shows from the hub. It is only asked for while the desktop asks.
	wantedAt   time.Time
	readings   map[string]json.RawMessage
	readingsAt time.Time
	outdated   bool // The hub answers, but doesn't know readings
	switches   []switchOn
	nudge      chan struct{} // Report now
	heard      chan struct{} // Closed at the next answer or failure
}

// PC is what the link needs from the computer.
type PC interface {
	Stats(detailed bool) Stats
	Apps() []App
	Programs() []App // Apps and everything else that can be opened by its name
	Running([]App) (running []string, playing string)
	Icon(App) (png []byte, full bool)
	Wallpaper() []byte
	Open(App) error
}

type Stats struct {
	CPU         float64 `json:"cpu"` // Percent
	MemoryUsed  uint64  `json:"memoryUsed"`
	MemoryTotal uint64  `json:"memoryTotal"`
	GPU         *GPU    `json:"gpu,omitempty"`
	Drives      []Drive `json:"drives"`
	Uptime      int64   `json:"uptime"` // Seconds
	Tailnet     []Peer  `json:"tailnet,omitempty"`
}

type GPU struct {
	Name        string  `json:"name"`
	Load        float64 `json:"load"`
	Temperature float64 `json:"temperature"`
	Power       float64 `json:"power"`
	MemoryUsed  float64 `json:"memoryUsed"` // MB, like the driver says it
	MemoryTotal float64 `json:"memoryTotal"`
}

type Drive struct {
	Name  string `json:"name"`
	Used  uint64 `json:"used"`
	Total uint64 `json:"total"`
}

// Peer is another device in the Tailscale network.
type Peer struct {
	Name   string `json:"name"`
	OS     string `json:"os"`
	Online bool   `json:"online"`
}

// App is a game or program that can be opened from the hub.
type App struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Game bool   `json:"game"`
	Icon []byte `json:"icon,omitempty"`
	Full bool   `json:"full"` // The icon fills its square

	path   string // What to open: a shortcut or an address like steam://
	target string // The program, if known
	folder string // Where a game is installed, if known
}

type report struct {
	Time      int64    `json:"time"`
	Name      string   `json:"name"`
	MAC       string   `json:"mac"`
	Version   string   `json:"version"`
	Stats     Stats    `json:"stats"`
	Running   []string `json:"running"`
	Playing   string   `json:"playing"`
	Message   string   `json:"message,omitempty"`
	AppsHash  string   `json:"appsHash"`
	Apps      []App    `json:"apps,omitempty"`
	PaperHash string   `json:"paperHash"`
	Paper     []byte   `json:"paper,omitempty"`

	Desktop bool       `json:"desktop,omitempty"` // The desktop is showing the hub's readings
	Switch  []switchOn `json:"switch,omitempty"`  // Lights and plugs that were pressed on it
}

type switchOn struct {
	ID         string `json:"id"`
	Action     string `json:"action"`               // turn_on or turn_off
	RGB        []int  `json:"rgb,omitempty"`        // Only to turn on, for lights with colours
	Brightness int    `json:"brightness,omitempty"` // 1 to 100
}

type answer struct {
	Commands  []string `json:"commands"` // Like pc/shut_down or open/<app>
	Watching  bool     `json:"watching"` // Someone is looking at the hub
	AppsHash  string   `json:"appsHash"` // What the hub has already
	PaperHash string   `json:"paperHash"`

	Readings map[string]json.RawMessage `json:"readings"` // home, machine and play, if Desktop
}

const (
	reportEvery = 3 * time.Second
	appsEvery   = 5 * time.Minute
	quietEvery  = time.Minute // How often to ask the graphics card while nobody is looking
	requestInfo = "hub request 1"

	desktopGone  = 15 * time.Second // After its last request
	readingsKeep = 30 * time.Second // One missed answer isn't worth a message
	mostSwitches = 10
)

func newLink(settings Settings, name, version string, modules []Module, pc PC) *Link {
	return &Link{Name: name, MAC: settings.MAC, Version: version, Modules: modules, PC: pc,
		server: settings.Server, key: settings.ServerKey, change: make(chan struct{}, 1), nudge: make(chan struct{}, 1), heard: make(chan struct{})}
}

// Readings is what the hub last said about batteries, lights, plugs, playing and itself, with a
// sentence if there is a problem. After a pause it waits a moment for new ones.
func (l *Link) Readings(ctx context.Context) (readings map[string]json.RawMessage, connected bool, problem string) {
	l.mutex.Lock()
	l.wantedAt = time.Now()
	wait := l.server != "" && l.status == "" && time.Since(l.readingsAt) > 2*reportEvery
	heard := l.heard
	l.mutex.Unlock()
	if wait {
		l.reportNow()
		select {
		case <-heard:
		case <-ctx.Done():
		case <-time.After(3 * time.Second):
		}
	}
	l.mutex.Lock()
	defer l.mutex.Unlock()
	switch {
	case l.server == "":
		return nil, false, ""
	case l.outdated:
		return nil, true, "Update Hub on the Umbrel to show this here."
	case time.Since(l.readingsAt) < readingsKeep:
		return l.readings, true, ""
	case l.status != "":
		return nil, true, strings.ToUpper(l.status[:1]) + l.status[1:] + "."
	}
	return nil, true, "Waiting for Hub on the Umbrel."
}

// Switch turns a light or plug on or off. The hub only does it if it listed that one.
func (l *Link) Switch(s switchOn) error {
	if s.ID == "" || len(s.ID) > 255 || s.Action != "turn_on" && s.Action != "turn_off" || len(s.RGB) > 3 {
		return errors.New("that can't be switched")
	}
	l.mutex.Lock()
	defer l.mutex.Unlock()
	if l.server == "" || l.status != "" {
		return errors.New("the hub can't be reached")
	}
	// While a colour is being chosen, only the latest one matters
	if last := len(l.switches) - 1; last >= 0 && s.Action == "turn_on" && l.switches[last].ID == s.ID && l.switches[last].Action == s.Action && s.RGB != nil && s.Brightness != 0 {
		l.switches[last] = s
		l.reportNow()
		return nil
	}
	if len(l.switches) == mostSwitches {
		return errors.New("too much at once")
	}
	l.switches = append(l.switches, s)
	l.reportNow()
	return nil
}

func (l *Link) reportNow() {
	select {
	case l.nudge <- struct{}{}:
	default:
	}
}

// Connect changes the server. It only keeps it if the server answers.
func (l *Link) Connect(server string, key []byte) error {
	address, err := url.Parse(server)
	if err != nil || address.Scheme != "http" && address.Scheme != "https" || address.Host == "" || len(key) != 32 {
		return errors.New("this isn't a valid link from the hub")
	}
	server = address.Scheme + "://" + address.Host
	if _, err := exchange(server, key, report{Time: time.Now().Unix(), Name: l.Name, MAC: l.MAC, Version: l.Version}); err != nil {
		return err
	}
	l.mutex.Lock()
	l.server, l.key = server, key
	l.mutex.Unlock()
	select {
	case l.change <- struct{}{}:
	default:
	}
	return nil
}

func (l *Link) Status() (server, status string) {
	l.mutex.Lock()
	defer l.mutex.Unlock()
	return l.server, l.status
}

func (l *Link) Run(ctx context.Context) {
	var (
		apps            []App
		appsHash        string
		paper           []byte
		paperHash       string
		appsAt, statsAt time.Time
		last            answer
		stats           Stats
		message         string
		failures        int
		answered        bool
	)
	for {
		wait := reportEvery
		l.mutex.Lock()
		server, key := l.server, l.key
		l.mutex.Unlock()
		if server == "" {
			wait = time.Hour // Until Connect
		} else {
			if time.Since(appsAt) > appsEvery {
				apps, paper = l.PC.Apps(), l.PC.Wallpaper()
				for i := range apps {
					apps[i].Icon, apps[i].Full = l.PC.Icon(apps[i])
				}
				appsHash, paperHash, appsAt = hashOf(apps), hashOf(paper), time.Now()
			}
			detailed := last.Watching || time.Since(statsAt) > quietEvery
			fresh := l.PC.Stats(detailed)
			if detailed {
				statsAt = time.Now()
			} else {
				fresh.GPU, fresh.Tailnet = stats.GPU, stats.Tailnet
			}
			stats = fresh
			r := report{Time: time.Now().Unix(), Name: l.Name, MAC: l.MAC, Version: l.Version, Stats: stats,
				Message: message, AppsHash: appsHash, PaperHash: paperHash}
			l.mutex.Lock()
			r.Desktop = time.Since(l.wantedAt) < desktopGone
			r.Switch, l.switches = l.switches, nil // Only sent once: a lamp that turns on minutes later is worse
			l.mutex.Unlock()
			r.Running, r.Playing = l.PC.Running(apps)
			if failures == 0 && answered && last.AppsHash != appsHash {
				r.Apps = apps
			}
			if failures == 0 && answered && last.PaperHash != paperHash && len(paper) > 0 {
				r.Paper = paper
			}
			got, err := exchange(server, key, r)
			if err != nil {
				if failures == 0 {
					log.Printf("The hub at %s doesn't answer: %v", server, err)
				}
				failures++
				wait = min(reportEvery*time.Duration(1+failures), 30*time.Second)
				l.hear(err.Error(), r.Desktop, nil)
			} else {
				failures, message = 0, ""
				l.hear("", r.Desktop, got.Readings)
				last, answered = got, true
				for _, command := range got.Commands {
					message = l.do(command, apps)
					wait = 0
				}
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-l.change:
			failures, answered = 0, false
		case <-l.nudge:
		case <-time.After(wait):
		}
	}
}

func (l *Link) hear(status string, asked bool, readings map[string]json.RawMessage) {
	l.mutex.Lock()
	defer l.mutex.Unlock()
	l.status = status
	if status == "" && asked {
		l.outdated = readings == nil
		l.readings, l.readingsAt = readings, time.Now()
	} else if status == "" {
		return // Not what Readings waits for
	}
	close(l.heard)
	l.heard = make(chan struct{})
}

// do only knows the actions of the modules and the apps this PC listed itself.
func (l *Link) do(command string, apps []App) string {
	log.Printf("The hub asked for %s", command)
	group, id, _ := strings.Cut(command, "/")
	if group == "open" {
		for _, app := range apps {
			if app.ID == id {
				if err := l.PC.Open(app); err != nil {
					log.Print(err)
					return app.Name + " couldn't be opened"
				}
				return "Opening " + app.Name
			}
		}
	}
	for _, module := range l.Modules {
		for _, action := range module.Actions {
			if module.ID == group && action.ID == id {
				return action.Run()
			}
		}
	}
	return "This PC doesn't know that command"
}

func hashOf(value any) string {
	content, _ := json.Marshal(value)
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:8])
}

var hubClient = &http.Client{Timeout: 20 * time.Second}

// exchange sends a report. The answer is tied to it, so an old one can't be played back.
func exchange(server string, key []byte, r report) (answer, error) {
	var a answer
	content, err := json.Marshal(r)
	if err != nil {
		return a, err
	}
	sealed, err := seal(key, content, []byte(requestInfo))
	if err != nil {
		return a, err
	}
	response, err := hubClient.Post(server+"/agent", "application/octet-stream", bytes.NewReader(sealed))
	if err != nil {
		return a, errors.New("the hub can't be reached")
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if err != nil {
		return a, err
	}
	if response.StatusCode != http.StatusOK {
		return a, fmt.Errorf("the hub refused: %s", strings.TrimSpace(string(body)))
	}
	if content, err = open(key, body, sealed[:12]); err != nil {
		return a, errors.New("the answer isn't from the hub")
	}
	return a, json.Unmarshal(content, &a)
}

func seal(key, content, info []byte) ([]byte, error) {
	gcm, err := newGCM(key)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	rand.Read(nonce)
	return gcm.Seal(nonce, nonce, content, info), nil
}

func open(key, sealed, info []byte) ([]byte, error) {
	gcm, err := newGCM(key)
	if err != nil {
		return nil, err
	}
	if len(sealed) < gcm.NonceSize() {
		return nil, errors.New("too short")
	}
	return gcm.Open(nil, sealed[:gcm.NonceSize()], sealed[gcm.NonceSize():], info)
}

func newGCM(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}
