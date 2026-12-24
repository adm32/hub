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
func pcModule(delay time.Duration, shutDown func() error) Module {
	var mutex sync.Mutex
	var timer *time.Timer

	start := func() string {
		mutex.Lock()
		defer mutex.Unlock()
		if timer == nil {
			log.Printf("Shutting down in %v", delay)
			timer = time.AfterFunc(delay, func() {
				mutex.Lock()
				timer = nil
				mutex.Unlock()
				if err := shutDown(); err != nil {
					log.Printf("Shutting down failed: %v", err)
				}
			})
		}
		return fmt.Sprintf("Shutting down in %.0f seconds", delay.Seconds())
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
			{ID: "shut_down", Name: "Shut Down", Icon: "mdi:power", Run: start},
			{ID: "cancel_shut_down", Name: "Cancel Shut Down", Icon: "mdi:close", Run: cancel},
		},
	}
}
