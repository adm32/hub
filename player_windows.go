package main

import (
	"errors"
	"fmt"
	"log"
	"math"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	combase      = windows.NewLazySystemDLL("combase.dll")
	roInitialize = combase.NewProc("RoInitialize")
	roFactory    = combase.NewProc("RoGetActivationFactory")
	createString = combase.NewProc("WindowsCreateString")
	deleteString = combase.NewProc("WindowsDeleteString")
	stringBuffer = combase.NewProc("WindowsGetStringRawBuffer")
	createObject = combase.NewProc("CoCreateInstance")

	sessionManagerID   = windows.GUID{Data1: 0x2050c4ee, Data2: 0x11a0, Data3: 0x57de, Data4: [8]byte{0xae, 0xd7, 0xc9, 0x7c, 0x70, 0x33, 0x82, 0x45}}
	asyncInfoID        = windows.GUID{Data1: 0x36, Data4: [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
	deviceEnumerator   = windows.GUID{Data1: 0xbcde0395, Data2: 0xe52f, Data3: 0x467c, Data4: [8]byte{0x8e, 0x3d, 0xc4, 0x57, 0x92, 0x91, 0x69, 0x2e}}
	deviceEnumeratorID = windows.GUID{Data1: 0xa95664d2, Data2: 0x9614, Data3: 0x4f35, Data4: [8]byte{0xa7, 0x46, 0xde, 0x8d, 0xb6, 0x36, 0x17, 0xe6}}
	endpointVolumeID   = windows.GUID{Data1: 0x5cdf2c82, Data2: 0x841e, Data3: 0x4546, Data4: [8]byte{0x97, 0x22, 0x0c, 0xf7, 0x40, 0x78, 0x22, 0x9a}}
)

// object is something of Windows with a table of methods. The first three are the same everywhere.
type object struct{ methods *[64]uintptr }

//go:uintptrescapes
func (o *object) call(method int, args ...uintptr) error {
	result, _, _ := syscall.SyscallN(o.methods[method], append([]uintptr{uintptr(unsafe.Pointer(o))}, args...)...)
	if int32(result) < 0 {
		return fmt.Errorf("Windows answered %#x", uint32(result))
	}
	return nil
}

func (o *object) release() {
	if o != nil {
		syscall.SyscallN(o.methods[2], uintptr(unsafe.Pointer(o)))
	}
}

// get is for the many methods that only return another object.
func (o *object) get(method int, args ...uintptr) (*object, error) {
	var other *object
	if err := o.call(method, append(args, uintptr(unsafe.Pointer(&other)))...); err != nil {
		return nil, err
	}
	if other == nil {
		return nil, errors.New("there is none")
	}
	return other, nil
}

// wait lets something finish that Windows does in the background, and releases it.
func (o *object) wait(result unsafe.Pointer) error {
	defer o.release()
	var info *object
	if err := o.call(0, uintptr(unsafe.Pointer(&asyncInfoID)), uintptr(unsafe.Pointer(&info))); err != nil {
		return err
	}
	defer info.release()
	for deadline := time.Now().Add(3 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		var status int32
		if err := info.call(7, uintptr(unsafe.Pointer(&status))); err != nil {
			return err
		}
		if status == 1 {
			return o.call(8, uintptr(result))
		}
		if status != 0 || time.Now().After(deadline) {
			return errors.New("the player didn't answer")
		}
	}
}

// player uses the media controls of Windows, the ones that also show up with the volume. All its
// calls run on one thread, which only starts when someone asks for something.
type player struct {
	hands   Hands
	start   sync.Once
	jobs    chan func()
	manager *object
	paused  []string // What it paused itself, to go on with the same
	skipped struct { // The last skip, because players take a while to tell their new position
		id     string
		to, at int64
	}
	silent bool // It already said that there is no sound
	title  struct {
		id, text string
		status   playerStatus
		at       time.Time
	}
}

func newPlayer(hands Hands) Player {
	if os.Getenv("HUB_DRY_RUN") != "" {
		return &pretendPlayer{}
	}
	return &player{hands: hands, jobs: make(chan func())}
}

func (p *player) run(job func() error) (err error) {
	p.start.Do(func() {
		go func() {
			runtime.LockOSThread()
			const anyThread = 1
			roInitialize.Call(anyThread)
			for job := range p.jobs {
				job()
			}
		}()
	})
	done := make(chan struct{})
	p.jobs <- func() { err = job(); close(done) }
	<-done
	return err
}

// session is one program that plays something.
type session struct {
	*object
	id     string
	status playerStatus
}

// sessions are all programs that play something, the one Windows thinks of first is the first.
func (p *player) sessions() (sessions []session, err error) {
	if p.manager == nil {
		name, _ := windows.UTF16FromString("Windows.Media.Control.GlobalSystemMediaTransportControlsSessionManager")
		var class uintptr
		createString.Call(uintptr(unsafe.Pointer(&name[0])), uintptr(len(name)-1), uintptr(unsafe.Pointer(&class)))
		defer deleteString.Call(class)
		var factory *object
		if result, _, _ := roFactory.Call(class, uintptr(unsafe.Pointer(&sessionManagerID)), uintptr(unsafe.Pointer(&factory))); int32(result) < 0 || factory == nil {
			return nil, errors.New("Windows' media controls aren't available")
		}
		defer factory.release()
		request, err := factory.get(6)
		if err != nil {
			return nil, err
		}
		if err = request.wait(unsafe.Pointer(&p.manager)); err != nil {
			return nil, err
		}
	}
	list, err := p.manager.get(7)
	if err != nil {
		p.manager.release() // Windows may have restarted its part
		p.manager = nil
		return nil, err
	}
	defer list.release()
	var count uint32
	if err = list.call(7, uintptr(unsafe.Pointer(&count))); err != nil {
		return nil, err
	}
	first := ""
	if current, err := p.manager.get(6); err == nil {
		first = current.name()
		current.release()
	}
	for i := range count {
		one, err := list.get(6, uintptr(i))
		if err != nil {
			continue
		}
		s := session{object: one, id: one.name(), status: playerIdle}
		if info, err := one.get(9); err == nil {
			var status int32
			if info.call(7, uintptr(unsafe.Pointer(&status))) == nil {
				switch status {
				case 4:
					s.status = playerPlaying
				case 5:
					s.status = playerPaused
				}
			}
			info.release()
		}
		if s.id == first {
			sessions = slices.Insert(sessions, 0, s)
		} else {
			sessions = append(sessions, s)
		}
	}
	return sessions, nil
}

func releaseAll(sessions []session) {
	for _, s := range sessions {
		s.release()
	}
}

// name is the program of a session, like Spotify.exe.
func (o *object) name() string { return o.words(6) }

// words is for the methods that return a text.
func (o *object) words(method int) string {
	var text uintptr
	if o.call(method, uintptr(unsafe.Pointer(&text))) != nil || text == 0 {
		return ""
	}
	defer deleteString.Call(text)
	var length uint32
	buffer, _, _ := stringBuffer.Call(text, uintptr(unsafe.Pointer(&length)))
	if buffer == 0 {
		return ""
	}
	return windows.UTF16ToString(unsafe.Slice(*(**uint16)(unsafe.Pointer(&buffer)), length))
}

// chosen is the session to use: the one of the app if given, else one that plays, else the first.
func chosen(sessions []session, app string) *session {
	var best *session
	for i := range sessions {
		s := &sessions[i]
		if app != "" && !strings.Contains(plain(s.id), plain(app)) {
			continue
		}
		if best == nil || s.status == playerPlaying && best.status != playerPlaying {
			best = s
		}
	}
	return best
}

func (p *player) Do(command, app string) error {
	method, ok := map[string]int{"play": 10, "pause": 11, "stop": 12, "next": 16, "previous": 17}[command]
	if !ok {
		return errors.New("the player doesn't know that command")
	}
	return p.run(func() error {
		sessions, err := p.sessions()
		if err != nil {
			return err
		}
		defer releaseAll(sessions)
		var targets []*session
		if command == "pause" && app == "" { // Everything, so that it is quiet
			for i := range sessions {
				if sessions[i].status == playerPlaying {
					targets = append(targets, &sessions[i])
				}
			}
			if len(targets) == 0 {
				return nil // It is quiet already
			}
			p.paused = nil
			for _, s := range targets {
				p.paused = append(p.paused, s.id)
			}
		} else if command == "play" && app == "" {
			for i := range sessions {
				if sessions[i].status == playerPlaying {
					return nil // It plays already
				}
				if slices.Contains(p.paused, sessions[i].id) {
					targets = append(targets, &sessions[i])
				}
			}
			p.paused = nil
		}
		if len(targets) == 0 {
			if s := chosen(sessions, app); s != nil {
				targets = append(targets, s)
			} else {
				return errNothingPlays
			}
		}
		for _, s := range targets {
			request, problem := s.get(method)
			if problem == nil {
				var worked bool
				if problem = request.wait(unsafe.Pointer(&worked)); problem == nil && !worked {
					problem = fmt.Errorf("%s can't %s", s.id, command)
				}
			}
			if problem != nil {
				err = problem
			}
		}
		return err
	})
}

func (p *player) Skip(by time.Duration, app string) error {
	return p.run(func() error {
		sessions, err := p.sessions()
		if err != nil {
			return err
		}
		defer releaseAll(sessions)
		s := chosen(sessions, app)
		if s == nil {
			return errNothingPlays
		}
		timeline, err := s.get(8)
		if err != nil {
			return err
		}
		defer timeline.release()
		var first, last, position, updated int64 // In units of 100 ns, the last one since 1601
		for method, value := range map[int]*int64{8: &first, 9: &last, 10: &position, 11: &updated} {
			if err = timeline.call(method, uintptr(unsafe.Pointer(value))); err != nil {
				return err
			}
		}
		if last <= first {
			return errors.New("this can't be skipped")
		}
		var clock windows.Filetime
		windows.GetSystemTimeAsFileTime(&clock)
		now := int64(clock.HighDateTime)<<32 | int64(clock.LowDateTime)
		if p.skipped.id == s.id && updated <= p.skipped.at && now-p.skipped.at < int64(time.Minute/100) {
			position, updated = p.skipped.to, p.skipped.at
		}
		if s.status == playerPlaying { // Players only tell the position now and then
			position += max(0, now-updated)
		}
		position = max(first, min(last, position+int64(by/100)))
		request, err := s.get(24, uintptr(position))
		if err != nil {
			return err
		}
		var worked bool
		if err = request.wait(unsafe.Pointer(&worked)); err == nil && !worked {
			err = errors.New("this can't be skipped")
		}
		p.skipped.id, p.skipped.to, p.skipped.at = s.id, position, now
		return err
	})
}

// volume gives the volume of the speakers that are used right now.
func (p *player) volume(use func(*object) error) error {
	return p.run(func() error {
		var enumerator *object
		const anyServer = 23
		if result, _, _ := createObject.Call(uintptr(unsafe.Pointer(&deviceEnumerator)), 0, anyServer, uintptr(unsafe.Pointer(&deviceEnumeratorID)), uintptr(unsafe.Pointer(&enumerator))); int32(result) < 0 || enumerator == nil {
			return errors.New("Windows' sound isn't available")
		}
		defer enumerator.release()
		const speakers, multimedia = 0, 1
		device, err := enumerator.get(4, speakers, multimedia)
		if err != nil {
			return err
		}
		defer device.release()
		volume, err := device.get(3, uintptr(unsafe.Pointer(&endpointVolumeID)), anyServer, 0)
		if err != nil {
			return err
		}
		defer volume.release()
		return use(volume)
	})
}

func (p *player) SetVolume(volume float32) error {
	return p.volume(func(v *object) error { return v.call(7, uintptr(math.Float32bits(max(0, min(1, volume)))), 0) })
}

func (p *player) SetMuted(muted bool) error {
	var value uintptr
	if muted {
		value = 1
	}
	return p.volume(func(v *object) error { return v.call(14, value, 0) })
}

const titleEvery = 5 * time.Second // The next song can come while the program goes on playing

// titleOf is what a program plays. It has to ask the program for that, so it doesn't do it each time.
func (p *player) titleOf(s *session) string {
	t := &p.title
	if t.id == s.id && t.status == s.status && time.Since(t.at) < titleEvery {
		return t.text
	}
	t.id, t.status, t.at = s.id, s.status, time.Now()
	request, err := s.get(7)
	if err != nil {
		t.text = ""
		return ""
	}
	var about *object
	if request.wait(unsafe.Pointer(&about)) != nil || about == nil {
		t.text = ""
		return ""
	}
	defer about.release()
	t.text = titleText(about.words(6), about.words(9))
	return t.text
}

func (p *player) State() PlayerState {
	state := PlayerState{Status: playerIdle}
	p.run(func() error {
		sessions, err := p.sessions()
		defer releaseAll(sessions)
		if s := chosen(sessions, ""); s != nil {
			state.Status = s.status
			state.Title = p.titleOf(s)
		}
		return err
	})
	if err := p.volume(func(v *object) error {
		var muted int32
		if err := v.call(9, uintptr(unsafe.Pointer(&state.Volume))); err != nil {
			return err
		}
		err := v.call(15, uintptr(unsafe.Pointer(&muted)))
		state.Muted = muted != 0
		return err
	}); err != nil && !p.silent {
		p.silent = true
		log.Printf("No volume: %v", err)
	}
	state.Volume = float32(math.Round(float64(state.Volume)*100) / 100)
	return state
}
