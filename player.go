package main

import (
	"errors"
	"strconv"
	"strings"
	"time"
)

// Player is whatever plays on this PC, in any program, and the PC's volume.
type Player interface {
	State() PlayerState
	// Do plays, pauses, stops, or goes to the next or previous one. The app can be empty.
	Do(command, app string) error
	Skip(by time.Duration, app string) error
	SetVolume(volume float32) error
	SetMuted(muted bool) error
}

type PlayerState struct {
	Status playerStatus
	Volume float32 // 0 to 1
	Muted  bool
	Title  string // What plays or is paused, like "Song – Artist"
}

type playerStatus uint64

// The numbers that Home Assistant knows them by.
const (
	playerIdle    playerStatus = 1
	playerPlaying playerStatus = 2
	playerPaused  playerStatus = 3
)

// playerCommands are in the order of Home Assistant's numbers for them.
var playerCommands = []string{"play", "pause", "stop", "mute", "unmute", "toggle", "volume_up", "volume_down"}

const volumeStep = 0.05

var errNothingPlays = errors.New("nothing is playing")

// control does what a person or Home Assistant asks for: one of playerCommands, next, previous, or
// a number of seconds to skip, like +30 or -10.
func control(p Player, command, app string) (string, error) {
	command = strings.ToLower(strings.TrimSpace(command))
	switch command {
	case "play", "pause", "stop", "next", "previous":
		return command, p.Do(command, app)
	case "toggle":
		if p.State().Status == playerPlaying {
			return "pause", p.Do("pause", app)
		}
		return "play", p.Do("play", app)
	case "mute", "unmute":
		return command, p.SetMuted(command == "mute")
	case "volume_up":
		return command, p.SetVolume(min(1, p.State().Volume+volumeStep))
	case "volume_down":
		return command, p.SetVolume(max(0, p.State().Volume-volumeStep))
	}
	seconds, err := strconv.Atoi(command)
	if err != nil || seconds == 0 || seconds < -24*3600 || seconds > 24*3600 {
		return "", errors.New("the player doesn't know that command")
	}
	return "skip", p.Skip(time.Duration(seconds)*time.Second, app)
}

const longestTitle = 250 // Home Assistant doesn't take more than 255

func titleText(title, artist string) string {
	text := strings.TrimSpace(title)
	if artist = strings.TrimSpace(artist); artist != "" && text != "" {
		text += " – " + artist
	}
	if letters := []rune(text); len(letters) > longestTitle {
		text = string(letters[:longestTitle])
	}
	return text
}
