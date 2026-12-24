package main

import (
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"log"
	"net/http"
)

//go:embed web/index.html
var indexPage []byte

// pageHandler serves the hub's page. It is only for this computer: other websites open in the
// browser can neither read it nor press its buttons.
func pageHandler(host string, device *Device, link *Link, connect func(server string, key []byte) error, remote *Remote, allow func(bool) error) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(indexPage)
	})
	mux.HandleFunc("GET /api/state", func(w http.ResponseWriter, r *http.Request) {
		address := ""
		if ip, err := localAddress(); err == nil {
			address = ip.String()
		}
		server, problem := link.Status()
		allowed, connected := remote.Status()
		writeJSON(w, map[string]any{
			"server":  server,
			"problem": problem,
			"version": device.Version,
			"address": address,
			"port":    devicePort,
			"key":     base64.StdEncoding.EncodeToString(device.Key),
			"modules": device.Modules,
			"remote":  map[string]bool{"on": allowed, "connected": connected},
		})
	})
	mux.HandleFunc("POST /api/connect", func(w http.ResponseWriter, r *http.Request) {
		var link struct {
			Server string `json:"server"`
			Key    []byte `json:"key"`
		}
		message := "Connected"
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&link); err != nil {
			message = "This isn't a valid link from the hub"
		} else if err = connect(link.Server, link.Key); err != nil {
			message = "Not connected: " + err.Error()
		}
		writeJSON(w, map[string]string{"message": message})
	})
	mux.HandleFunc("POST /api/remote", func(w http.ResponseWriter, r *http.Request) {
		var wanted struct{ On bool }
		err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&wanted)
		if err == nil {
			err = allow(wanted.On)
		}
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		writeJSON(w, map[string]bool{"ok": true})
	})
	// For a desktop on this computer: what the hub on the Umbrel knows, without any key.
	mux.HandleFunc("GET /api/home", func(w http.ResponseWriter, r *http.Request) {
		readings, connected, problem := link.Readings(r.Context())
		state := map[string]any{"connected": connected, "problem": problem}
		for _, name := range []string{"home", "machine", "play"} {
			if value, ok := readings[name]; ok {
				state[name] = value
			}
		}
		writeJSON(w, state)
	})
	mux.HandleFunc("POST /api/home", func(w http.ResponseWriter, r *http.Request) {
		var pressed switchOn
		err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&pressed)
		if err == nil {
			err = link.Switch(pressed)
		}
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		writeJSON(w, map[string]bool{"ok": true})
	})
	mux.HandleFunc("POST /api/{module}/{action}", func(w http.ResponseWriter, r *http.Request) {
		for _, module := range device.Modules {
			for _, action := range module.Actions {
				if module.ID == r.PathValue("module") && action.ID == r.PathValue("action") {
					writeJSON(w, map[string]string{"message": action.Run()})
					return
				}
			}
		}
		http.NotFound(w, r)
	})
	protected := http.NewCrossOriginProtection().Handler(mux)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != host { // Another website's name that points to this computer
			http.Error(w, "Open http://"+host, http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Security-Policy", "default-src 'self' 'unsafe-inline'; frame-ancestors 'none'")
		w.Header().Set("Cache-Control", "no-store")
		protected.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(value); err != nil {
		log.Print(err)
	}
}
