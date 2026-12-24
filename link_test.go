package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

type testPC struct {
	pretend
	opened chan string
}

func (testPC) Apps() []App { return []App{{ID: "a1", Name: "Game", Game: true, path: "steam://1"}} }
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

func TestOldAnswersAreRefused(t *testing.T) {
	key := make([]byte, 32)
	sealed, _ := seal(key, []byte("{}"), []byte("first request"))
	if _, err := open(key, sealed, []byte("other request")); err == nil {
		t.Error("accepted")
	}
}
