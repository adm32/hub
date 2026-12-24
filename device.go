package main

import (
	"bufio"
	"encoding/binary"
	"errors"
	"hash/fnv"
	"io"
	"log"
	"net"
	"strings"
	"time"

	"github.com/flynn/noise"
)

// Device lets Home Assistant connect with its ESPHome integration, and shows it the actions of all
// modules as buttons. The protocol is described at
// https://developers.esphome.io/architecture/api/protocol_details/ and always encrypted here.
type Device struct {
	Name    string
	MAC     string
	Version string
	Key     []byte
	Modules []Module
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
	listDoneResponse    = 19
	listButtonResponse  = 61
	buttonPressRequest  = 62
	encryptedFrame      = 1
	maxFrame            = 4096
	handshakeTimeout    = 10 * time.Second
	idleTimeout         = 3 * time.Minute // Home Assistant sends a ping every 20 seconds
	encryptionAlgorithm = "NoiseAPIInit"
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
	for {
		connection.SetDeadline(time.Now().Add(idleTimeout))
		kind, content, err := c.readMessage()
		if err != nil {
			return err
		}
		switch kind {
		case helloRequest:
			err = c.writeMessage(helloResponse, fields{}.number(1, 1).number(2, 10).text(4, d.id()))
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
	return c.writeMessage(listDoneResponse, nil)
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
	hash := fnv.New32a()
	hash.Write([]byte(buttonID(module, action)))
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
