// Hub runs in the background on a PC. Home Assistant controls the PC through it, and its page at
// http://127.0.0.1:47600 is the start of one place to control everything from.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const (
	devicePort = 6053
	pageHost   = "127.0.0.1:47600"
)

var version = "dev" // Set when building

func main() {
	background := flag.Bool("background", false, "don't open the page")
	flag.Parse()
	page, err := net.Listen("tcp", pageHost)
	if err != nil { // The hub is already running, so just show its page
		openPage("http://" + pageHost)
		return
	}
	if err := serve(page, *background); err != nil {
		log.Fatal(err)
	}
}

func serve(page net.Listener, background bool) error {
	folder, err := os.UserConfigDir()
	if err != nil {
		return err
	}
	folder = filepath.Join(folder, "Hub")
	if err = os.MkdirAll(folder, 0o700); err != nil {
		return err
	}
	logFile, err := os.Create(filepath.Join(folder, "hub.log"))
	if err != nil {
		return err
	}
	defer logFile.Close()
	log.SetOutput(logFile)

	settings, err := loadSettings(folder)
	for ; err != nil; settings, err = loadSettings(folder) { // Like without a network on the first start
		log.Printf("Trying again in 10 seconds: %v", err)
		time.Sleep(10 * time.Second)
	}
	name, err := os.Hostname()
	if err != nil {
		return err
	}
	hands, computer := newHands(), newComputer()
	player := newPlayer(hands)
	device := &Device{Name: name, MAC: settings.MAC, Version: version, Key: settings.Key, Modules: modules(hands),
		Player: player, Untouched: untouched, Services: voiceServices(computer, player, hands, openPage, func() { comeForward(hands) }, findVideo)}
	listener, err := net.Listen("tcp4", fmt.Sprintf(":%d", devicePort))
	if err != nil {
		return err
	}
	log.Printf("Hub %s started as %s", version, name)

	link := newLink(settings, name, version, device.Modules, computer)
	go link.Run(context.Background())
	remote := newRemote(link, hands, settings.Remote)
	remote.Player = player
	go remote.Run(context.Background())
	var saving sync.Mutex
	connect := func(server string, key []byte) error {
		if err := link.Connect(server, key); err != nil {
			return err
		}
		defer remote.Reconnect()
		saving.Lock()
		defer saving.Unlock()
		settings.Server, settings.ServerKey = link.server, key
		return settings.save(folder)
	}
	allow := func(allowed bool) error {
		saving.Lock()
		defer saving.Unlock()
		settings.Remote = allowed
		remote.Allow(allowed)
		return settings.save(folder)
	}

	failed := make(chan error, 2)
	go func() { failed <- device.Serve(listener) }()
	go func() {
		server := &http.Server{Handler: pageHandler(pageHost, device, link, connect, remote, allow), ReadHeaderTimeout: 5 * time.Second}
		failed <- server.Serve(page)
	}()
	if !background {
		openPage("http://" + pageHost)
	}
	err = <-failed
	log.Print(err)
	return err
}
