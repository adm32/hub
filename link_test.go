package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type testPC struct {
	pretend
	opened chan string
}

func (testPC) Apps() []App       { return []App{{ID: "a1", Name: "Game", Game: true, path: "steam://1"}} }
func (t testPC) Programs() []App { return t.Apps() }
func (p testPC) Open(a App) error {
	p.opened <- a.path
	return nil
}

func TestLink(t *testing.T) {
	key := make([]byte, 32)
	reports := make(chan report, 50)
	first := true
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		content, err := open(key, body, []byte(requestInfo))
		if err != nil {
			http.Error(w, "wrong key", 401)
			return
		}
		var got report
		json.Unmarshal(content, &got)
		a := answer{AppsHash: "old", PaperHash: "x"}
		if got.AppsHash != "" && first {
			first = false
			a.Commands = []string{"open/a1", "open/unknown", "pc/format"}
		}
		content, _ = json.Marshal(a)
		sealed, _ := seal(key, content, body[:12])
		w.Write(sealed)
		reports <- got
	}))
	defer server.Close()

	pc := testPC{opened: make(chan string, 5)}
	link := newLink(Settings{}, "PC", "1", nil, pc)
	if err := link.Connect(server.URL, append([]byte{1}, key[1:]...)); err == nil {
		t.Error("connected with a wrong key")
	}
	if err := link.Connect("file:///x", key); err == nil {
		t.Error("connected to a file")
	}
	if err := link.Connect(server.URL+"/anything", key); err != nil {
		t.Fatal(err)
	}
	<-reports
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go link.Run(ctx)
	<-reports
	select {
	case path := <-pc.opened:
		if path != "steam://1" {
			t.Error(path)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the game wasn't opened")
	}
	apps, message := false, false
	for !apps || !message {
		select {
		case got := <-reports:
			apps = apps || len(got.Apps) == 1
			message = message || got.Message == "This PC doesn't know that command"
		case <-time.After(8 * time.Second):
			t.Fatal("apps sent:", apps, "message sent:", message)
		}
	}
}

// The desktop's page gets the hub's readings, and what is pressed there reaches the hub once.
func TestDesktop(t *testing.T) {
	key := make([]byte, 32)
	reports := make(chan report, 50)
	var old atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		content, _ := open(key, body, []byte(requestInfo))
		var got report
		json.Unmarshal(content, &got)
		a := map[string]any{"commands": []string{}}
		if got.Desktop && !old.Load() {
			a["readings"] = map[string]any{"home": map[string]any{"things": []string{"lamp"}}, "secret": 1}
		}
		content, _ = json.Marshal(a)
		sealed, _ := seal(key, content, body[:12])
		w.Write(sealed)
		reports <- got
	}))
	defer server.Close()
	link := newLink(Settings{}, "PC", "1", nil, pretend{})
	page := pageHandler("127.0.0.1:47600", &Device{Key: key}, link, nil, newRemote(link, pretendHands{}, false), nil)
	ask := func(method, body string) (int, string) {
		request := httptest.NewRequest(method, "/api/home", strings.NewReader(body))
		request.Host = "127.0.0.1:47600"
		response := httptest.NewRecorder()
		page.ServeHTTP(response, request)
		return response.Code, strings.TrimSpace(response.Body.String())
	}
	if _, text := ask("GET", ""); text != `{"connected":false,"problem":""}` {
		t.Error(text)
	}
	if status, _ := ask("POST", `{"id":"light.a","action":"turn_on"}`); status != 400 {
		t.Error("switched without a hub")
	}
	if err := link.Connect(server.URL, key); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go link.Run(ctx)
	<-reports // From Connect
	<-reports
	started := time.Now()
	if _, text := ask("GET", ""); text != `{"connected":true,"home":{"things":["lamp"]},"problem":""}` || time.Since(started) > time.Second {
		t.Error(text, time.Since(started))
	}
	if status, text := ask("POST", `{"id":"light.a","action":"explode"}`); status != 400 {
		t.Error(text)
	}
	if status, text := ask("POST", `{"id":"light.a","action":"turn_on"}`); status != 200 {
		t.Error(text)
	}
	got := <-reports
	for len(got.Switch) == 0 && time.Since(started) < 2*time.Second { // Earlier ones may be on their way
		got = <-reports
	}
	if len(got.Switch) != 1 || got.Switch[0].ID != "light.a" || got.Switch[0].Action != "turn_on" || time.Since(started) > 2*time.Second {
		t.Error(got.Switch, time.Since(started))
	}
	if got := <-reports; len(got.Switch) != 0 {
		t.Error("sent twice")
	}
	// Colours that come faster than the reports are not saved up
	link.mutex.Lock()
	link.switches = nil
	link.mutex.Unlock()
	for i := 1; i <= 30; i++ {
		if status, text := ask("POST", fmt.Sprintf(`{"id":"light.a","action":"turn_on","rgb":[%d,0,9],"brightness":40}`, i)); status != 200 {
			t.Error(text)
		}
	}
	for got = <-reports; len(got.Switch) == 0 || got.Switch[len(got.Switch)-1].RGB[0] != 30; got = <-reports {
		if len(got.Switch) > 1 {
			t.Error("saved up", got.Switch)
		}
	}
	if got.Switch[0].Brightness != 40 || len(got.Switch[0].RGB) != 3 {
		t.Error(got.Switch)
	}
	old.Store(true)
	for len(reports) > 0 {
		<-reports
	}
	<-reports
	time.Sleep(100 * time.Millisecond)
	if _, text := ask("GET", ""); !strings.Contains(text, "Update Hub") {
		t.Error(text)
	}
}

func TestOldAnswersAreRefused(t *testing.T) {
	key := make([]byte, 32)
	sealed, _ := seal(key, []byte("{}"), []byte("first request"))
	if _, err := open(key, sealed, []byte("other request")); err == nil {
		t.Error("accepted")
	}
}
