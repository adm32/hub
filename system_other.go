//go:build !windows

package main

import (
	"errors"
	"log"
)

func shutDownPC() error {
	return errors.New("only works on Windows")
}

func openPage(url string) error {
	log.Printf("Open %s", url)
	return nil
}

// newComputer is a pretend PC, to try the hub without Windows.
func newComputer() PC { return pretend{} }

func newHands() Hands { return pretendHands{} }
