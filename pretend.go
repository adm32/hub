package main

// pretend is a PC for the tests and for trying the hub without Windows.
type pretend struct{}

func (pretend) Stats(bool) Stats {
	return Stats{CPU: 12, MemoryUsed: 8 << 30, MemoryTotal: 16 << 30, Drives: []Drive{}}
}
func (pretend) Apps() []App                      { return []App{} }
func (pretend) Running([]App) ([]string, string) { return []string{}, "" }
func (pretend) Icon(App) ([]byte, bool)          { return nil, false }
func (pretend) Wallpaper() []byte                { return nil }
func (pretend) Open(App) error                   { return nil }

// pretendHands do nothing.
type pretendHands struct{}

func (pretendHands) Move(int, int) error      { return nil }
func (pretendHands) Button(int, bool) error   { return nil }
func (pretendHands) Wheel(int, int) error     { return nil }
func (pretendHands) Key(string, bool) error   { return nil }
func (pretendHands) Type(string) error        { return nil }
func (pretendHands) Front() Window            { return Window{} }
func (pretendHands) Close(string, bool) error { return nil }
