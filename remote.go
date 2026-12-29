package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
)

// Hands are the mouse and keyboard of this PC.
type Hands interface {
	Move(dx, dy int) error
	Button(button int, down bool) error // 0 left, 1 right, 2 middle
	Wheel(x, y int) error               // 120 is one notch
	Key(name string, down bool) error
	Type(text string) error
	Front() Window
	Windows() []Window                 // Everything that is open and can be closed
	Close(id string, force bool) error // Only a window that Front or Windows returned with this id
}

// Window is the one in front.
type Window struct {
	ID   string `json:"id"` // Empty if there is nothing to close, like on the desktop
	Name string `json:"name"`
	// It fills the whole screen
	full bool
	// The name of the file it runs from, like chrome
	program string
}

// Remote lets a phone or tablet be the mouse and keyboard of this PC, through the hub on the home
// server. It keeps one connection open, so the first touch already moves the pointer. While nobody
// uses it, that costs one small message every 20 seconds.
type Remote struct {
	link  *Link
	hands Hands
	// Player is for the volume
	Player Player

	mutex     sync.Mutex
	allowed   bool
	connected bool
	stop      context.CancelFunc
	change    chan struct{}
	held      map[string]func() // Lets go of the buttons and keys that are down
}

// touch is what a phone sends. Only one of these is set.
type touch struct {
	Move    []int    `json:"m,omitempty"`
	Button  []int    `json:"b,omitempty"` // Button, 1 for down
	Wheel   []int    `json:"w,omitempty"`
	Keys    []string `json:"k,omitempty"` // Pressed together, like ctrl and c
	Text    string   `json:"t,omitempty"`
	Erase   int      `json:"x,omitempty"` // Characters before the cursor
	Release bool     `json:"r,omitempty"`
	Ping    int64    `json:"p,omitempty"`
	Front   bool     `json:"f,omitempty"`
	Close   string   `json:"c,omitempty"`
	Force   string   `json:"q,omitempty"`
	Zoom    int      `json:"z,omitempty"` // Like the wheel
	Sound   []int    `json:"v,omitempty"` // Volume from 0 to 100 and 1 for muted. Empty only asks
}

type reply struct {
	Ping   int64   `json:"p,omitempty"`
	Front  *Window `json:"f,omitempty"`
	Closed string  `json:"c,omitempty"` // The id of a window that is gone
	Error  string  `json:"e,omitempty"`
	Sound  []int   `json:"v,omitempty"` // The same as in a touch
}

const (
	keepAlive    = 20 * time.Second
	remoteGone   = 50 * time.Second // Without any sign of the hub
	farthestMove = 4000
	longestText  = 2000
)

func newRemote(link *Link, hands Hands, allowed bool) *Remote {
	return &Remote{link: link, hands: hands, allowed: allowed, change: make(chan struct{}, 1), held: map[string]func(){}}
}

func (r *Remote) Status() (allowed, connected bool) {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	return r.allowed, r.connected
}

// Allow turns the remote on or off. Off also ends the connection.
func (r *Remote) Allow(allowed bool) {
	r.mutex.Lock()
	r.allowed = allowed
	r.mutex.Unlock()
	r.Reconnect()
}

// Reconnect is for when the hub or the permission changed.
func (r *Remote) Reconnect() {
	r.mutex.Lock()
	if r.stop != nil {
		r.stop()
	}
	r.mutex.Unlock()
	select {
	case r.change <- struct{}{}:
	default:
	}
}

func (r *Remote) Run(ctx context.Context) {
	failures := 0
	for ctx.Err() == nil {
		wait := time.Hour // Until something changes
		r.link.mutex.Lock()
		server, key := r.link.server, r.link.key
		r.link.mutex.Unlock()
		if allowed, _ := r.Status(); allowed && server != "" {
			worked, err := r.session(ctx, server, key)
			if worked {
				failures = 0
			}
			if failures == 0 {
				log.Printf("The remote's connection ended: %v", err)
			}
			failures++
			wait = min(time.Duration(failures)*2*time.Second, 30*time.Second)
		}
		select {
		case <-ctx.Done():
		case <-r.change:
			failures = 0
		case <-time.After(wait):
		}
	}
}

// remoteClient has no time limit for the whole request, because the connection stays open.
var remoteClient = &http.Client{Transport: &http.Transport{ResponseHeaderTimeout: 10 * time.Second, TLSHandshakeTimeout: 10 * time.Second}}

func (r *Remote) session(parent context.Context, server string, key []byte) (worked bool, err error) {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	r.mutex.Lock()
	r.stop = cancel
	r.mutex.Unlock()

	content, _ := json.Marshal(map[string]int64{"time": time.Now().Unix()})
	hello, err := seal(key, content, []byte(remoteInfo))
	if err != nil {
		return false, err
	}
	request, err := http.NewRequestWithContext(ctx, "POST", server+"/remote", bytes.NewReader(hello))
	if err != nil {
		return false, err
	}
	request.Header.Set("Connection", "Upgrade")
	request.Header.Set("Upgrade", remoteUpgrade)
	response, err := remoteClient.Do(request)
	if err != nil {
		return false, errors.New("the hub can't be reached")
	}
	defer response.Body.Close()
	connection, ok := response.Body.(io.ReadWriteCloser)
	if response.StatusCode != http.StatusSwitchingProtocols || !ok {
		text, _ := io.ReadAll(io.LimitReader(response.Body, 200))
		return false, fmt.Errorf("the hub refused: %d %s", response.StatusCode, strings.TrimSpace(string(text)))
	}
	go func() { // Reading doesn't stop by itself
		<-ctx.Done()
		connection.Close()
	}()
	silent := time.AfterFunc(remoteGone, cancel)
	defer silent.Stop()

	reader := bufio.NewReader(connection)
	answer := make([]byte, 12+12+16)
	if _, err = io.ReadFull(reader, answer); err != nil {
		return false, err
	}
	hubNonce, err := open(key, answer, hello[:12])
	if err != nil {
		return false, errors.New("the answer isn't from the hub")
	}
	s, err := newStream(connection, reader, key, hello[:12], hubNonce, true)
	if err != nil {
		return false, err
	}
	if err = s.write(nil); err != nil {
		return false, err
	}
	r.setConnected(true)
	defer r.setConnected(false)
	defer r.release()
	go func() {
		ticker := time.NewTicker(keepAlive)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if s.write(nil) != nil {
					cancel()
					return
				}
			}
		}
	}()
	answers := func(a reply) {
		content, _ := json.Marshal(a)
		s.write(content)
	}
	for {
		content, err := s.read()
		if err != nil {
			return true, err
		}
		silent.Reset(remoteGone)
		if len(content) == 0 {
			continue
		}
		var t touch
		if json.Unmarshal(content, &t) != nil {
			continue
		}
		if err := r.do(t, answers); err != nil {
			answers(reply{Error: err.Error()})
		}
	}
}

func (r *Remote) setConnected(connected bool) {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	r.connected = connected
}

func within(value, limit int) int { return max(-limit, min(limit, value)) }

func (r *Remote) do(t touch, answer func(reply)) error {
	switch {
	case len(t.Move) == 2:
		return r.hands.Move(within(t.Move[0], farthestMove), within(t.Move[1], farthestMove))
	case len(t.Wheel) == 2:
		return r.hands.Wheel(within(t.Wheel[0], farthestMove), within(t.Wheel[1], farthestMove))
	case len(t.Button) == 2:
		button, down := t.Button[0], t.Button[1] == 1
		if button < 0 || button > 2 {
			return nil
		}
		name := fmt.Sprint("button ", button)
		if !down {
			if r.held[name] == nil {
				return nil // It was already let go
			}
			delete(r.held, name)
		} else {
			r.held[name] = func() { r.hands.Button(button, false) }
		}
		return r.hands.Button(button, down)
	case len(t.Keys) > 0 && len(t.Keys) <= 5:
		if slices.Contains(t.Keys, "win") && slices.Contains(t.Keys, "l") {
			return errors.New("a locked PC can only be opened with its own keyboard")
		}
		return press(r.hands, t.Keys)
	case t.Text != "" || t.Erase > 0:
		for range min(t.Erase, longestText) {
			if err := press(r.hands, []string{"backspace"}); err != nil {
				return err
			}
		}
		if letters := []rune(t.Text); len(letters) > longestText {
			t.Text = string(letters[:longestText])
		}
		return r.hands.Type(t.Text)
	case t.Zoom != 0:
		if err := r.hands.Key("ctrl", true); err != nil {
			return err
		}
		err := r.hands.Wheel(0, within(t.Zoom, farthestMove))
		if up := r.hands.Key("ctrl", false); err == nil {
			err = up
		}
		return err
	case t.Sound != nil && r.Player != nil:
		if len(t.Sound) > 1 {
			if err := r.Player.SetMuted(t.Sound[1] == 1); err != nil {
				return err
			}
		}
		if len(t.Sound) > 0 {
			return r.Player.SetVolume(float32(max(0, min(100, t.Sound[0]))) / 100)
		}
		sound := r.Player.State()
		muted := 0
		if sound.Muted {
			muted = 1
		}
		answer(reply{Sound: []int{int(math.Round(float64(sound.Volume) * 100)), muted}})
	case t.Release:
		r.release()
	case t.Ping != 0:
		answer(reply{Ping: t.Ping})
	case t.Front:
		front := r.hands.Front()
		answer(reply{Front: &front})
	case t.Close != "" || t.Force != "":
		id, force := t.Close, false
		if t.Force != "" {
			id, force = t.Force, true
		}
		log.Printf("The remote closes %s, by force: %v", id, force)
		return r.hands.Close(id, force)
	}
	return nil
}

// press holds the keys down in order and lets them go in the opposite one. If one doesn't exist,
// nothing stays down.
func press(hands Hands, keys []string) (err error) {
	for i, key := range keys {
		if err = hands.Key(key, true); err != nil {
			keys = keys[:i]
			break
		}
	}
	for i := len(keys) - 1; i >= 0; i-- {
		if up := hands.Key(keys[i], false); err == nil {
			err = up
		}
	}
	return err
}

// release is for when a phone goes away while it holds a button.
func (r *Remote) release() {
	for name, letGo := range r.held {
		letGo()
		delete(r.held, name)
	}
}
