package main

import (
	"bufio"
	"encoding/binary"
	"errors"
	"hash/fnv"
	"io"
	"log"
	"math"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/flynn/noise"
)

// Device lets Home Assistant connect with its ESPHome integration, and shows it the actions of all
// modules as buttons, what plays on the PC as a media player, and the services. The protocol is described at
// https://developers.esphome.io/architecture/api/protocol_details/ and always encrypted here.
type Device struct {
	Name    string
	MAC     string
	Version string
	Key     []byte
	Modules []Module

	Player   Player
	Services []Service
	// Untouched is how long nobody used the mouse or keyboard
	Untouched func() time.Duration
}

// Message types, from https://github.com/esphome/esphome/blob/dev/esphome/components/api/api.proto
const (
	helloRequest        = 1
	helloResponse       = 2
	loginRequest        = 3
	loginResponse       = 4
	disconnectRequest   = 5
	disconnectResponse  = 6
	pingRequest         = 7
	pingResponse        = 8
	deviceInfoRequest   = 9
	deviceInfoResponse  = 10
	listRequest         = 11
	listBinaryResponse  = 12
	listTextResponse    = 18
	listDoneResponse    = 19
	subscribeStates     = 20
	binaryStateResponse = 21
	textStateResponse   = 27
	listServiceResponse = 41
	executeService      = 42
	listButtonResponse  = 61
	buttonPressRequest  = 62
	listPlayerResponse  = 63
	playerStateResponse = 64
	playerCommand       = 65
	serviceResponse     = 131
	encryptedFrame      = 1
	maxFrame            = 4096
	handshakeTimeout    = 10 * time.Second
	idleTimeout         = 3 * time.Minute // Home Assistant sends a ping every 20 seconds
	encryptionAlgorithm = "NoiseAPIInit"

	playerEvery = 2 * time.Second // How often to look at what plays, while Home Assistant is connected
	playerSoon  = 300 * time.Millisecond
)

func (d *Device) Serve(listener net.Listener) error {
	for {
		connection, err := listener.Accept()
		if err != nil {
			return err
		}
		go func() {
			defer connection.Close()
			if err := d.talk(connection); err != nil && !errors.Is(err, io.EOF) {
				log.Printf("Connection from %v ended: %v", connection.RemoteAddr(), err)
			}
		}()
	}
}

// client is an encrypted connection.
type client struct {
	connection net.Conn
	reader     *bufio.Reader
	send       *noise.CipherState
	receive    *noise.CipherState
	writing    sync.Mutex
}

func (c *client) readFrame() ([]byte, error) {
	header := make([]byte, 3)
	if _, err := io.ReadFull(c.reader, header[:1]); err != nil {
		return nil, err
	}
	if header[0] != encryptedFrame {
		c.connection.Write([]byte{encryptedFrame, 0, 0}) // Tells Home Assistant to ask for the key
		return nil, errors.New("not encrypted")
	}
	if _, err := io.ReadFull(c.reader, header[1:]); err != nil {
		return nil, err
	}
	size := binary.BigEndian.Uint16(header[1:])
	if size > maxFrame {
		return nil, errors.New("message too long")
	}
	frame := make([]byte, size)
	_, err := io.ReadFull(c.reader, frame)
	return frame, err
}

func (c *client) writeFrame(content []byte) error {
	frame := binary.BigEndian.AppendUint16([]byte{encryptedFrame}, uint16(len(content)))
	_, err := c.connection.Write(append(frame, content...))
	return err
}

func (c *client) writeMessage(kind uint16, content []byte) error {
	c.writing.Lock()
	defer c.writing.Unlock()
	message := binary.BigEndian.AppendUint16(nil, kind)
	message = binary.BigEndian.AppendUint16(message, uint16(len(content)))
	encrypted, err := c.send.Encrypt(nil, nil, append(message, content...))
	if err != nil {
		return err
	}
	return c.writeFrame(encrypted)
}

func (c *client) readMessage() (kind uint16, content []byte, err error) {
	frame, err := c.readFrame()
	if err != nil {
		return 0, nil, err
	}
	message, err := c.receive.Decrypt(nil, nil, frame)
	if err != nil {
		return 0, nil, err
	}
	if len(message) < 4 {
		return 0, nil, errors.New("message too short")
	}
	return binary.BigEndian.Uint16(message), message[4:], nil
}

// connect agrees on the encryption. It only works if the other side knows the key.
func (d *Device) connect(connection net.Conn) (*client, error) {
	c := &client{connection: connection, reader: bufio.NewReader(connection)}
	hello, err := c.readFrame()
	if err != nil {
		return nil, err
	}
	prologue := binary.BigEndian.AppendUint16([]byte(encryptionAlgorithm), uint16(len(hello)))
	handshake, err := noise.NewHandshakeState(noise.Config{
		CipherSuite:  noise.NewCipherSuite(noise.DH25519, noise.CipherChaChaPoly, noise.HashSHA256),
		Pattern:      noise.HandshakeNN,
		Prologue:     append(prologue, hello...),
		PresharedKey: d.Key,
	})
	if err != nil {
		return nil, err
	}
	answer := "\x01" + d.id() + "\x00" + strings.ReplaceAll(d.MAC, ":", "") + "\x00"
	if err = c.writeFrame([]byte(answer)); err != nil {
		return nil, err
	}
	frame, err := c.readFrame()
	if err != nil {
		return nil, err
	}
	if len(frame) == 0 || frame[0] != 0 {
		return nil, errors.New("handshake refused")
	}
	if _, _, _, err = handshake.ReadMessage(nil, frame[1:]); err != nil {
		c.writeFrame([]byte("\x01Handshake MAC failure")) // Home Assistant then asks for the key again
		return nil, errors.New("wrong key")
	}
	response, receive, send, err := handshake.WriteMessage([]byte{0}, nil)
	if err != nil {
		return nil, err
	}
	c.receive, c.send = receive, send
	return c, c.writeFrame(response)
}

func (d *Device) talk(connection net.Conn) error {
	connection.SetDeadline(time.Now().Add(handshakeTimeout))
	c, err := d.connect(connection)
	if err != nil {
		return err
	}
	log.Printf("Connected to %v", connection.RemoteAddr())
	changed, gone := make(chan struct{}, 1), make(chan struct{})
	defer close(gone)
	following := false
	change := func() {
		select {
		case changed <- struct{}{}:
		default:
		}
	}
	for {
		connection.SetDeadline(time.Now().Add(idleTimeout))
		kind, content, err := c.readMessage()
		if err != nil {
			return err
		}
		switch kind {
		case helloRequest:
			err = c.writeMessage(helloResponse, fields{}.number(1, 1).number(2, 13).text(4, d.id()))
		case loginRequest:
			err = c.writeMessage(loginResponse, nil)
		case pingRequest:
			err = c.writeMessage(pingResponse, nil)
		case deviceInfoRequest:
			err = c.writeMessage(deviceInfoResponse, d.info())
		case listRequest:
			err = d.list(c)
		case buttonPressRequest:
			d.press(content)
		case subscribeStates:
			if d.Player != nil && !following {
				following = true
				go d.follow(c, changed, gone)
			}
		case playerCommand:
			d.play(content)
			change()
		case executeService:
			go func() { // Opening a player can take a while
				d.serve(c, content)
				change()
			}()
		case disconnectRequest:
			c.writeMessage(disconnectResponse, nil)
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// id is the name in the form ESPHome devices have, like my-pc.
func (d *Device) id() string {
	return strings.Trim(strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			return r
		}
		return '-'
	}, strings.ToLower(d.Name)), "-")
}

func (d *Device) info() []byte {
	return fields{}.text(2, d.id()).text(3, strings.ToUpper(d.MAC)).
		text(8, "adm32.Hub").text(9, d.Version).text(13, d.Name).number(19, 1)
}

func (d *Device) list(c *client) error {
	for _, module := range d.Modules {
		for _, action := range module.Actions {
			button := fields{}.text(1, buttonID(module, action)).fixed(2, buttonKey(module, action)).
				text(3, action.Name).text(5, action.Icon)
			if err := c.writeMessage(listButtonResponse, button); err != nil {
				return err
			}
		}
	}
	if d.Player != nil {
		player := fields{}.text(1, playerID).fixed(2, keyOf(playerID)).text(3, "Player").text(5, "mdi:play-box").
			number(8, 1).number(11, playerFeatures)
		if err := c.writeMessage(listPlayerResponse, player); err != nil {
			return err
		}
		title := fields{}.text(1, titleID).fixed(2, keyOf(titleID)).text(3, "Now Playing").text(5, "mdi:play-box-outline")
		if err := c.writeMessage(listTextResponse, title); err != nil {
			return err
		}
		use := fields{}.text(1, useID).fixed(2, keyOf(useID)).text(3, "In Use").text(5, "occupancy").text(8, "mdi:account-circle-outline")
		if err := c.writeMessage(listBinaryResponse, use); err != nil {
			return err
		}
	}
	for _, service := range d.Services {
		const text, tellsProblems = 3, 100
		message := fields{}.text(1, service.Name).fixed(2, keyOf(service.Name)).number(4, tellsProblems)
		for _, arg := range service.Args {
			message = message.text(3, string(fields{}.text(1, arg).number(2, text)))
		}
		if err := c.writeMessage(listServiceResponse, message); err != nil {
			return err
		}
	}
	return c.writeMessage(listDoneResponse, nil)
}

const (
	playerID = "player"
	titleID  = "now_playing"
	useID    = "in_use"

	notInUse = 5 * time.Minute // Without a touch, and without anything playing
)

// playerFeatures are Home Assistant's numbers for what the player can do. Without them it refuses to
// change the volume and shows no buttons.
const playerFeatures = 1 /* pause */ | 1<<2 /* volume */ | 1<<3 /* mute */ | 1<<10 /* louder, quieter */ | 1<<12 /* stop */ | 1<<14 /* play */

// follow tells Home Assistant what plays, whenever that changes.
func (d *Device) follow(c *client, changed, gone <-chan struct{}) {
	var told PlayerState
	usedBefore, first := false, true
	for {
		state := d.Player.State()
		if state.Title != told.Title || first {
			if c.writeMessage(textStateResponse, fields{}.fixed(1, keyOf(titleID)).text(2, state.Title)) != nil {
				return
			}
		}
		used := state.Status == playerPlaying || d.Untouched == nil || d.Untouched() < notInUse
		if used != usedBefore || first {
			answer := fields{}.fixed(1, keyOf(useID))
			if used {
				answer = answer.number(2, 1)
			}
			if c.writeMessage(binaryStateResponse, answer) != nil {
				return
			}
			usedBefore = used
		}
		first = false
		if state != told {
			muted := uint64(0)
			if state.Muted {
				muted = 1
			}
			message := fields{}.fixed(1, keyOf(playerID)).number(2, uint64(state.Status)).fixed(3, math.Float32bits(state.Volume)).number(4, muted)
			if c.writeMessage(playerStateResponse, message) != nil {
				return
			}
			told = state
		}
		select {
		case <-gone:
			return
		case <-changed:
			time.Sleep(playerSoon) // Players need a moment
		case <-time.After(playerEvery):
		}
	}
}

func (d *Device) play(content []byte) {
	command, volume := uint64(len(playerCommands)), float32(-1)
	hasCommand := false
	isPlayer := false
	eachField(content, func(field, number uint64, _ []byte) {
		switch field {
		case 1:
			isPlayer = number == uint64(keyOf(playerID))
		case 2:
			hasCommand = number != 0
			command = 0 // Zeros aren't sent
		case 3:
			command = number
		case 4:
			volume = 0
		case 5:
			volume = math.Float32frombits(uint32(number))
		}
	})
	if d.Player == nil || !isPlayer {
		return
	}
	if volume >= 0 {
		if err := d.Player.SetVolume(volume); err != nil {
			log.Printf("Volume: %v", err)
		}
	}
	if hasCommand && command < uint64(len(playerCommands)) {
		done, err := control(d.Player, playerCommands[command], "")
		log.Printf("Home Assistant's player command %s: %s %v", playerCommands[command], done, err)
	}
}

func (d *Device) serve(c *client, content []byte) error {
	var key, call uint64
	var args []string
	eachField(content, func(field, number uint64, message []byte) {
		switch field {
		case 1:
			key = number
		case 2:
			arg := ""
			eachField(message, func(field, _ uint64, text []byte) {
				if field == 4 {
					arg = string(text)
				}
			})
			args = append(args, arg)
		case 3:
			call = number
		}
	})
	problem := errors.New("this PC doesn't know that")
	for _, service := range d.Services {
		if uint64(keyOf(service.Name)) == key && len(args) == len(service.Args) {
			var done string
			done, problem = service.Run(args)
			log.Printf("Home Assistant asked for %s %q: %s %v", service.Name, args, done, problem)
		}
	}
	if call == 0 {
		return nil // It doesn't want to know
	}
	answer := fields{}.number(1, call)
	if problem == nil {
		answer = answer.number(2, 1)
	} else {
		answer = answer.text(3, problem.Error())
	}
	return c.writeMessage(serviceResponse, answer)
}

func (d *Device) press(content []byte) {
	if len(content) < 5 || content[0] != 1<<3|5 { // Field 1, 4 bytes
		return
	}
	key := binary.LittleEndian.Uint32(content[1:])
	for _, module := range d.Modules {
		for _, action := range module.Actions {
			if buttonKey(module, action) == key {
				log.Printf("Home Assistant pressed %s: %s", action.Name, action.Run())
			}
		}
	}
}

func buttonID(module Module, action Action) string {
	return module.ID + "_" + action.ID
}

// buttonKey stays the same when other modules are added or removed.
func buttonKey(module Module, action Action) uint32 {
	return keyOf(buttonID(module, action))
}

func keyOf(id string) uint32 {
	hash := fnv.New32a()
	hash.Write([]byte(id))
	return hash.Sum32()
}

// fields is a message in the Protocol Buffers format.
type fields []byte

func (f fields) number(field, value uint64) fields {
	return binary.AppendUvarint(binary.AppendUvarint(f, field<<3), value)
}

func (f fields) text(field uint64, value string) fields {
	f = binary.AppendUvarint(f, field<<3|2)
	return append(binary.AppendUvarint(f, uint64(len(value))), value...)
}

func (f fields) fixed(field uint64, value uint32) fields {
	return binary.LittleEndian.AppendUint32(binary.AppendUvarint(f, field<<3|5), value)
}

// eachField reads such a message, up to the first part that makes no sense.
func eachField(content []byte, do func(field, number uint64, text []byte)) {
	for len(content) > 0 {
		tag, size := binary.Uvarint(content)
		if size <= 0 {
			return
		}
		content = content[size:]
		var number uint64
		var text []byte
		switch tag & 7 {
		case 0:
			if number, size = binary.Uvarint(content); size <= 0 {
				return
			}
		case 1:
			if size = 8; len(content) < size {
				return
			}
			number = binary.LittleEndian.Uint64(content)
		case 2:
			length, start := binary.Uvarint(content)
			if start <= 0 || length > uint64(len(content)-start) {
				return
			}
			size = start + int(length)
			text = content[start:size]
		case 5:
			if size = 4; len(content) < size {
				return
			}
			number = uint64(binary.LittleEndian.Uint32(content))
		default:
			return
		}
		content = content[size:]
		do(tag>>3, number, text)
	}
}
