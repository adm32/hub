package main

import (
	"encoding/json"
	"image"
	"sort"
	"strconv"
	"strings"
)

func parseGraphics(line string) *GPU {
	line, _, _ = strings.Cut(line, "\n")
	parts := strings.Split(strings.TrimSpace(line), ", ")
	if len(parts) != 6 {
		return nil
	}
	number := func(i int) float64 { n, _ := strconv.ParseFloat(parts[i], 64); return n } // 0 for [N/A]
	name := strings.TrimPrefix(strings.TrimPrefix(parts[0], "NVIDIA "), "GeForce ")
	return &GPU{name, number(1), number(2), number(3), number(4), number(5)}
}

func parseTailnet(content []byte) []Peer {
	type node struct {
		HostName, DNSName, OS string
		Online                bool
	}
	var status struct {
		Self node
		Peer map[string]node
	}
	if json.Unmarshal(content, &status) != nil || status.Self.DNSName == "" {
		return nil
	}
	add := func(n node) Peer {
		name, _, _ := strings.Cut(n.DNSName, ".") // iPhones all call themselves localhost
		if name == "" {
			name = n.HostName
		}
		return Peer{name, n.OS, n.Online}
	}
	peers := []Peer{add(status.Self)}
	for _, n := range status.Peer {
		peers = append(peers, add(n))
	}
	sort.Slice(peers, func(i, j int) bool { return peers[i].Name < peers[j].Name })
	return peers
}

// fillsSquare tells icons that are a whole picture from ones with an own shape.
func fillsSquare(icon *image.RGBA) bool {
	size := icon.Rect.Dx()
	inset := size / 12
	for _, p := range [][2]int{{inset, size / 2}, {size - 1 - inset, size / 2}, {size / 2, inset}, {size / 2, size - 1 - inset},
		{size / 6, size / 6}, {size - 1 - size/6, size / 6}, {size / 6, size - 1 - size/6}, {size - 1 - size/6, size - 1 - size/6}} {
		if icon.RGBAAt(p[0], p[1]).A < 250 {
			return false
		}
	}
	return true
}
