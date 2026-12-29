package main

// Module is one part of the hub, like the PC. It shows up as a card on the hub's page, and its
// actions also show up as buttons in Home Assistant. To add one, write a function that returns it
// and list it in modules().
type Module struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Actions     []Action `json:"actions"`
}

// Action is something a module can do.
type Action struct {
	ID   string `json:"id"` // Unique in its module. Home Assistant knows the button by it.
	Name string `json:"name"`
	Icon string `json:"-"` // For Home Assistant, from https://pictogrammers.com/library/mdi/

	// Run does it and returns a short message for the person who asked for it.
	Run func() string `json:"-"`
}

func modules(hands Hands) []Module {
	pc := pcModule(shutDownDelay, shutDownPC, restartPC)
	pc.Actions = append(pc.Actions, Action{ID: "show_desktop", Name: "Show Desktop", Icon: "mdi:monitor", Run: func() string {
		if err := press(hands, []string{"win", "d"}); err != nil {
			return "Not done: " + err.Error()
		}
		return "Showing the desktop"
	}})
	pc.Actions = append(pc.Actions, Action{ID: "show_windows", Name: "Show Windows", Icon: "mdi:dock-window", Run: func() string {
		if err := press(hands, []string{"win", "shift", "m"}); err != nil {
			return "Not done: " + err.Error()
		}
		return "Showing the windows again"
	}})
	pc.Actions = append(pc.Actions, Action{ID: "close_window", Name: "Close Window", Icon: "mdi:close-box", Run: func() string {
		window := hands.Front()
		if window.ID == "" {
			return "There is no window to close"
		}
		if err := hands.Close(window.ID, false); err != nil {
			return "Not closed: " + err.Error()
		}
		return "Closing " + window.Name
	}})
	if startGameMode := gameMode(); startGameMode != nil {
		pc.Actions = append(pc.Actions, Action{ID: "game_mode", Name: "Game Mode", Icon: "mdi:controller", Run: func() string {
			if err := startGameMode(); err != nil {
				return "Game Mode couldn't be opened"
			}
			return "Opening Game Mode"
		}})
	}
	return []Module{pc}
}
