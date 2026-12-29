package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

type testHands struct {
	mutex sync.Mutex
	done  []string
}

func (h *testHands) note(format string, values ...any) error {
	h.mutex.Lock()
	defer h.mutex.Unlock()
	h.done = append(h.done, fmt.Sprintf(format, values...))
	return nil
}
func (h *testHands) take() []string {
	h.mutex.Lock()
	defer h.mutex.Unlock()
	done := h.done
	h.done = nil
	return done
}
func (h *testHands) Move(x, y int) error           { return h.note("move %d %d", x, y) }
func (h *testHands) Button(b int, d bool) error    { return h.note("button %d %v", b, d) }
func (h *testHands) Wheel(x, y int) error          { return h.note("wheel %d %d", x, y) }
func (h *testHands) Type(t string) error           { return h.note("type %s", t) }
func (h *testHands) Front() Window                 { return Window{ID: "1-2", Name: "Game"} }
func (h *testHands) Windows() []Window             { return nil }
func (h *testHands) Close(id string, f bool) error { return h.note("close %s %v", id, f) }
func (h *testHands) Key(k string, d bool) error {
	if k == "unknown" {
		return errors.New("unknown")
	}
	return h.note("%s %v", k, d)
}

func TestTouches(t *testing.T) {
	hands := &testHands{}
	r := newRemote(&Link{}, hands, true)
	r.Player = &pretendPlayer{}
	var answers []reply
	for _, test := range []struct {
		touch touch
		want  []string
		fails bool
	}{
		{touch{Move: []int{5, -9999999}}, []string{"move 5 -4000"}, false},
		{touch{Move: []int{5}}, nil, false},
		{touch{Wheel: []int{0, 120}}, []string{"wheel 0 120"}, false},
		{touch{Keys: []string{"ctrl", "c"}}, []string{"ctrl true", "c true", "c false", "ctrl false"}, false},
		{touch{Keys: []string{"ctrl", "unknown"}}, []string{"ctrl true", "ctrl false"}, true},
		{touch{Keys: []string{"win", "l"}}, nil, true},
		{touch{Keys: []string{"a", "a", "a", "a", "a", "a"}}, nil, false},
		{touch{Text: "ő", Erase: 1}, []string{"backspace true", "backspace false", "type ő"}, false},
		{touch{Button: []int{7, 1}}, nil, false},
		{touch{Button: []int{0, 0}}, nil, false},
		{touch{Button: []int{0, 1}}, []string{"button 0 true"}, false},
		{touch{Release: true}, []string{"button 0 false"}, false},
		{touch{Release: true}, nil, false},
		{touch{Close: "1-2"}, []string{"close 1-2 false"}, false},
		{touch{Force: "1-2"}, []string{"close 1-2 true"}, false},
		{touch{Ping: 4}, nil, false},
		{touch{Front: true}, nil, false},
		{touch{Zoom: -30}, []string{"ctrl true", "wheel 0 -30", "ctrl false"}, false},
		{touch{Sound: []int{}}, nil, false},
		{touch{Sound: []int{30}}, nil, false},
		{touch{Sound: []int{130, 1}}, nil, false},
		{touch{Sound: []int{}}, nil, false},
	} {
		err := r.do(test.touch, func(a reply) { answers = append(answers, a) })
		if got := hands.take(); !reflect.DeepEqual(got, test.want) || (err != nil) != test.fails {
			t.Errorf("%+v: %v %v", test.touch, got, err)
		}
	}
	if len(answers) != 4 || answers[0].Ping != 4 || answers[1].Front.Name != "Game" ||
		!reflect.DeepEqual(answers[2].Sound, []int{50, 0}) || !reflect.DeepEqual(answers[3].Sound, []int{100, 1}) {
		t.Error(answers)
	}
}

func TestRemoteConnection(t *testing.T) {
	key := make([]byte, 32)
	streams := make(chan *stream, 5)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hello, _ := io.ReadAll(r.Body)
		if _, err := open(key, hello, []byte(remoteInfo)); err != nil || r.Header.Get("Upgrade") != remoteUpgrade {
			t.Error("not a hello", err)
			return
		}
		nonce := make([]byte, 12)
		answer, _ := seal(key, nonce, hello[:12])
		connection, buffer, _ := w.(http.Hijacker).Hijack()
		connection.Write(append([]byte("HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: "+remoteUpgrade+"\r\n\r\n"), answer...))
		s, _ := newStream(connection, bufio.NewReader(buffer.Reader), key, hello[:12], nonce, false)
		if first, err := s.read(); err != nil || len(first) != 0 {
			t.Error("no sign of life", err)
		}
		streams <- s
	}))
	defer server.Close()

	hands := &testHands{}
	remote := newRemote(newLink(Settings{Server: server.URL, ServerKey: key}, "PC", "1", nil, pretend{}), hands, false)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go remote.Run(ctx)
	select {
	case <-streams:
		t.Fatal("connected without permission")
	case <-time.After(300 * time.Millisecond):
	}
	remote.Allow(true)
	next := func() *stream {
		t.Helper()
		select {
		case s := <-streams:
			return s
		case <-time.After(6 * time.Second):
			t.Fatal("didn't connect")
			return nil
		}
	}
	until := func(want string) {
		t.Helper()
		var all []string
		for range 100 {
			if all = append(all, hands.take()...); strings.Join(all, ",") == want {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Errorf("%v instead of %s", all, want)
	}
	s := next()
	s.write([]byte(`{"b":[0,1]}`))
	s.write([]byte(`nonsense`))
	s.write([]byte(`{"m":[1,2]}`))
	until("button 0 true,move 1 2")
	s.connection.Close() // The network fails while a button is down
	until("button 0 false")
	s = next()
	s.write([]byte(`{"p":5}`))
	if got, err := s.read(); err != nil || string(got) != `{"p":5}` {
		t.Error(string(got), err)
	}
	if _, connected := remote.Status(); !connected {
		t.Error("doesn't know it is connected")
	}
	remote.Allow(false)
	if _, err := s.read(); err == nil {
		t.Error("still connected after it was turned off")
	}
}
