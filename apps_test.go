package main

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

func shortcut(target string) []byte {
	content := make([]byte, 76)
	binary.LittleEndian.PutUint32(content, 76)
	content[20] = 3
	content = append(content, 2, 0, 9, 9) // The list, to skip
	info := make([]byte, 28)
	info[4], info[8], info[16] = 28, 1, 28
	info = append(append(info, target...), 0)
	binary.LittleEndian.PutUint32(info, uint32(len(info)))
	return append(content, info...)
}

func TestFindApps(t *testing.T) {
	root := t.TempDir()
	write := func(name, content string) {
		path := filepath.Join(root, name)
		os.MkdirAll(filepath.Dir(path), 0o700)
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("desktop/Chrome.lnk", string(shortcut(`C:\Chrome\chrome.exe`)))
	write("desktop/God of War.lnk", string(shortcut(`D:\Games\GoW\GoW.exe`)))
	write("desktop/BeamNG.url", "[InternetShortcut]\r\nURL=steam://rungameid/284160\r\n")
	write("desktop/Fort.url", "[InternetShortcut]\r\nURL=com.epicgames.launcher://apps/fn%3A4fe%3AFortnite?action=launch&silent=true\r\n")
	write("desktop/notes.txt", "")
	write("desktop/broken.lnk", "L")
	write("steam/steamapps/appmanifest_284160.acf", "\"AppState\"\n{\n\t\"appid\"\t\t\"284160\"\n\t\"name\"\t\t\"BeamNG.drive\"\n\t\"installdir\"\t\t\"BeamNG\"\n}")
	write("steam/steamapps/appmanifest_5.acf", "\"AppState\"\n{\n\t\"appid\"\t\t\"5\"\n\t\"name\"\t\t\"skate.\"\n\t\"installdir\"\t\t\"skate\"\n}")
	write("epic/1.item", `{"AppName":"Fortnite","DisplayName":"Fortnite","InstallLocation":"D:\\Epic\\Fortnite","LaunchExecutable":"f.exe"}`)

	apps := findApps(places{Desktops: []string{root + "/desktop"}, Steam: root + "/steam", Epic: root + "/epic",
		Games: map[string]bool{`d:\games\gow\gow.exe`: true}})
	byName := map[string]App{}
	for _, app := range apps {
		byName[app.Name] = app
	}
	if len(apps) != 6 || byName["Chrome"].Game || !byName["God of War"].Game || !byName["BeamNG"].Game || !byName["Fort"].Game || !byName["skate."].Game {
		t.Fatalf("%+v", apps)
	}
	if byName["Fort"].folder != `D:\Epic\Fortnite` {
		t.Error(byName["Fort"])
	}
	running, playing := runningApps(apps, []string{`C:\Chrome\chrome.exe`, `d:\epic\fortnite\bin\F.exe`, `D:\Games\GoW\GoW.exe`}, `D:\Games\GoW\GoW.exe`)
	if len(running) != 3 || playing != byName["God of War"].ID {
		t.Error(running, playing)
	}
}

func TestParse(t *testing.T) {
	gpu := parseGraphics("NVIDIA GeForce RTX 4060, 6, 31, [N/A], 1229, 8188\r\n")
	if gpu == nil || gpu.Name != "RTX 4060" || gpu.Temperature != 31 || gpu.Power != 0 || gpu.MemoryTotal != 8188 {
		t.Error(gpu)
	}
	if parseGraphics("") != nil {
		t.Error("a card out of nothing")
	}
	peers := parseTailnet([]byte(`{"Self":{"DNSName":"pc.x.ts.net.","OS":"windows","Online":true},"Peer":{"k":{"HostName":"localhost","DNSName":"iphone.x.ts.net.","OS":"iOS"}}}`))
	if len(peers) != 2 || peers[0].Name != "iphone" || peers[0].Online || !peers[1].Online {
		t.Error(peers)
	}
}
