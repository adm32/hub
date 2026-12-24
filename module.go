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

func modules() []Module {
	return []Module{
		pcModule(shutDownDelay, shutDownPC),
	}
}
