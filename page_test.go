package main

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestPageIsOnlyForThisComputer(t *testing.T) {
	shutDowns := 0
	pc := pcModule(time.Hour, func() error { return nil }, func() error { return nil })
	pc.Actions[0].Run = func() string { shutDowns++; return "ok" }
	page := pageHandler("127.0.0.1:47600", &Device{Key: make([]byte, 32), Modules: []Module{pc}}, &Link{}, nil, newRemote(&Link{}, pretendHands{}, false), nil)

	for _, test := range []struct {
		name, method, path, host, origin string
		status, shutDowns                int
	}{
		{"page", "GET", "/", "127.0.0.1:47600", "", 200, 0},
		{"state", "GET", "/api/state", "127.0.0.1:47600", "", 200, 0},
		{"state under another name", "GET", "/api/state", "example.com:47600", "", 403, 0},
		{"button on another website", "POST", "/api/pc/shut_down", "127.0.0.1:47600", "https://example.com", 403, 0},
		{"button by a link", "GET", "/api/pc/shut_down", "127.0.0.1:47600", "", 405, 0},
		{"unknown button", "POST", "/api/pc/explode", "127.0.0.1:47600", "http://127.0.0.1:47600", 404, 0},
		{"button", "POST", "/api/pc/shut_down", "127.0.0.1:47600", "http://127.0.0.1:47600", 200, 1},
		{"readings", "GET", "/api/home", "127.0.0.1:47600", "", 200, 0},
		{"readings under another name", "GET", "/api/home", "example.com:47600", "", 403, 0},
		{"lamp on another website", "POST", "/api/home", "127.0.0.1:47600", "https://example.com", 403, 0},
		{"remote on another website", "POST", "/api/remote", "127.0.0.1:47600", "https://example.com", 403, 0},
	} {
		shutDowns = 0
		request := httptest.NewRequest(test.method, test.path, nil)
		request.Host = test.host
		if test.origin != "" {
			request.Header.Set("Origin", test.origin)
		}
		response := httptest.NewRecorder()
		page.ServeHTTP(response, request)
		if response.Code != test.status || shutDowns != test.shutDowns {
			t.Errorf("%s: status %d, %d shutdowns: %s", test.name, response.Code, shutDowns, response.Body)
		}
		if test.name == "state" && !strings.Contains(response.Body.String(), `"name":"Shut Down"`) {
			t.Error(response.Body)
		}
	}
}
