package main

import (
	"bufio"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"io"
	"sync"
)

// This file is the same in adm32/hub and in src/hub of adm32/umbrel-app-store.

const (
	remoteInfo    = "hub remote 1"
	remoteUpgrade = "hub-remote"
	largestFrame  = 8 << 10
)

// stream is an encrypted connection between the PC and the hub that stays open. Each one has its own
// keys, and each frame its own number, so nothing can be read, changed, repeated or left out.
type stream struct {
	connection io.ReadWriteCloser
	reader     *bufio.Reader
	in, out    cipher.AEAD
	received   uint64

	mutex sync.Mutex // For writing
	sent  uint64
}

func newStream(connection io.ReadWriteCloser, reader *bufio.Reader, key, pcNonce, hubNonce []byte, isPC bool) (*stream, error) {
	salt := append(append([]byte{}, pcNonce...), hubNonce...)
	side := func(name string) (cipher.AEAD, error) {
		k, err := hkdf.Key(sha256.New, key, salt, remoteInfo+" "+name, 32)
		if err != nil {
			return nil, err
		}
		return newGCM(k)
	}
	fromPC, err := side("from the PC")
	if err != nil {
		return nil, err
	}
	toPC, err := side("to the PC")
	if err != nil {
		return nil, err
	}
	s := &stream{connection: connection, reader: reader, in: fromPC, out: toPC}
	if isPC {
		s.in, s.out = toPC, fromPC
	}
	return s, nil
}

func number(n uint64) []byte {
	nonce := make([]byte, 12)
	binary.BigEndian.PutUint64(nonce[4:], n)
	return nonce
}

func (s *stream) write(content []byte) error {
	if len(content) > largestFrame {
		return errors.New("too long")
	}
	s.mutex.Lock()
	defer s.mutex.Unlock()
	frame := make([]byte, 2, 2+len(content)+s.out.Overhead())
	frame = s.out.Seal(frame, number(s.sent), content, nil)
	binary.BigEndian.PutUint16(frame, uint16(len(frame)-2))
	s.sent++
	_, err := s.connection.Write(frame)
	return err
}

func (s *stream) read() ([]byte, error) {
	var size [2]byte
	if _, err := io.ReadFull(s.reader, size[:]); err != nil {
		return nil, err
	}
	length := int(binary.BigEndian.Uint16(size[:]))
	if length > largestFrame+s.in.Overhead() {
		return nil, errors.New("too long")
	}
	frame := make([]byte, length)
	if _, err := io.ReadFull(s.reader, frame); err != nil {
		return nil, err
	}
	content, err := s.in.Open(frame[:0], number(s.received), frame, nil)
	s.received++
	return content, err
}
