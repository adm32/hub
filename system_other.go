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
