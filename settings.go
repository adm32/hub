package main

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"io/fs"
	"net"
	"os"
	"path/filepath"
)

// Settings are created on the first start and kept in the user's settings folder.
type Settings struct {
	Key []byte `json:"key"` // Encrypts the connection to Home Assistant, which has to know it
	MAC string `json:"mac"` // How Home Assistant recognizes this computer

	// The hub on the home server, once connected
	Server    string `json:"server,omitempty"`
	ServerKey []byte `json:"serverKey,omitempty"`

	// Phones may use the mouse and keyboard, through the hub on the home server
	Remote bool `json:"remote,omitempty"`
}

func loadSettings(folder string) (Settings, error) {
	file := filepath.Join(folder, "settings.json")
	var settings Settings
	content, err := os.ReadFile(file)
	if err == nil {
		if err = json.Unmarshal(content, &settings); err == nil && len(settings.Key) != 32 {
			err = errors.New("the key in " + file + " is damaged")
		}
		return settings, err
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return settings, err
	}
	settings.Key = make([]byte, 32)
	rand.Read(settings.Key)
	if settings.MAC, err = macAddress(); err != nil {
		return settings, err
	}
	return settings, settings.save(folder)
}

func (s Settings) save(folder string) error {
	content, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	file := filepath.Join(folder, "settings.json")
	if err = os.WriteFile(file+".new", content, 0o600); err != nil {
		return err
	}
	return os.Rename(file+".new", file)
}

// localAddress returns the address other devices at home reach this computer at.
func localAddress() (net.IP, error) {
	connection, err := net.Dial("udp4", "192.0.2.1:9") // Only looks up the route, sends nothing
	if err != nil {
		return nil, err
	}
	defer connection.Close()
	return connection.LocalAddr().(*net.UDPAddr).IP, nil
}

func macAddress() (string, error) {
	ip, err := localAddress()
	if err != nil {
		return "", err
	}
	interfaces, err := net.Interfaces()
	if err != nil {
		return "", err
	}
	for _, i := range interfaces {
		addresses, _ := i.Addrs()
		for _, address := range addresses {
			if network, ok := address.(*net.IPNet); ok && network.IP.Equal(ip) && len(i.HardwareAddr) == 6 {
				return i.HardwareAddr.String(), nil
			}
		}
	}
	return "", errors.New("no network connection found")
}
