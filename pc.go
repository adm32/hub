package main

import (
	"fmt"
	"log"
	"sync"
	"time"
)

// Time to cancel, in case a voice command was misheard
const shutDownDelay = 10 * time.Second

// pcModule controls the computer the hub runs on.
func pcModule(delay time.Duration, shutDown, restart func() error) Module {
	var mutex sync.Mutex
	var timer *time.Timer

	soon := func(what string, do func() error) func() string {
		return func() string {
			mutex.Lock()
			defer mutex.Unlock()
			if timer != nil { // The last wish counts
				timer.Stop()
			}
			log.Printf("%s in %v", what, delay)
			var mine *time.Timer
			mine = time.AfterFunc(delay, func() {
				mutex.Lock()
				current := timer == mine
				if current {
					timer = nil
				}
				mutex.Unlock()
				if !current {
					return
				}
				if err := do(); err != nil {
					log.Printf("%s failed: %v", what, err)
				}
			})
			timer = mine
			return fmt.Sprintf("%s in %.0f seconds", what, delay.Seconds())
		}
	}
	cancel := func() string {
		mutex.Lock()
		defer mutex.Unlock()
		if timer == nil || !timer.Stop() {
			return "Nothing to cancel"
		}
		timer = nil
		log.Print("Shutdown canceled")
		return "Shutdown canceled"
	}

	return Module{
		ID:          "pc",
		Name:        "PC",
		Description: "This computer",
		Actions: []Action{
			{ID: "shut_down", Name: "Shut Down", Icon: "mdi:power", Run: soon("Shutting down", shutDown)},
			{ID: "cancel_shut_down", Name: "Cancel Shut Down", Icon: "mdi:close", Run: cancel},
			{ID: "restart", Name: "Restart", Icon: "mdi:restart", Run: soon("Restarting", restart)},
		},
	}
}
