package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode/utf16"
)

// places is where to look for games and programs.
type places struct {
	Desktops []string        // Folders with shortcuts
	Steam    string          // Steam's folder
	Epic     string          // The folder with Epic's .item files
	Games    map[string]bool // Programs Windows knows as games, in lower case
}

type installed struct{ id, name, folder, address string }

// findApps lists the shortcuts on the desktop, then installed games that have none there.
func findApps(p places) []App {
	steam, epic := steamGames(p.Steam), epicGames(p.Epic)
	apps := []App{}
	seen := map[string]bool{}
	add := func(app App) {
		app.ID = hashOf(app.path)
		if key := strings.ToLower(app.Name); !seen[key] {
			seen[key] = true
			apps = append(apps, app)
		}
	}
	for _, desktop := range p.Desktops {
		files, _ := os.ReadDir(desktop)
		for _, file := range files {
			extension := strings.ToLower(filepath.Ext(file.Name()))
			if extension != ".lnk" && extension != ".url" {
				continue
			}
			path := filepath.Join(desktop, file.Name())
			content, err := os.ReadFile(path)
			if err != nil {
				continue
			}
			app := App{Name: strings.TrimSuffix(file.Name(), filepath.Ext(file.Name())), path: path}
			if extension == ".lnk" {
				app.target = shortcutTarget(content)
				app.Game = p.Games[strings.ToLower(app.target)]
				for _, game := range append(steam, epic...) {
					if app.target != "" && inside(app.target, game.folder) {
						app.Game, app.folder = true, game.folder
					}
				}
			} else {
				address := internetAddress(content)
				for _, game := range append(steam, epic...) {
					if game.id != "" && addressIsFor(address, game.id) {
						app.folder = game.folder
						seen[strings.ToLower(game.name)] = true
					}
				}
				app.Game = strings.HasPrefix(address, "steam://rungameid/") || strings.HasPrefix(address, "com.epicgames.launcher://apps/")
			}
			add(app)
		}
	}
	for _, game := range append(steam, epic...) {
		add(App{Name: game.name, Game: true, path: game.address, folder: game.folder})
	}
	return apps
}

// runningApps finds which apps run, and which game is played. The one in front wins.
func runningApps(apps []App, processes []string, front string) (running []string, playing string) {
	running = []string{}
	for _, app := range apps {
		matches := func(process string) bool {
			return process != "" && (strings.EqualFold(process, app.target) || app.folder != "" && inside(process, app.folder))
		}
		found := false
		for _, process := range processes {
			found = found || matches(process)
		}
		if !found {
			continue
		}
		running = append(running, app.ID)
		if app.Game && (playing == "" || matches(front)) {
			playing = app.ID
		}
	}
	return running, playing
}

func inside(path, folder string) bool {
	folder = strings.ToLower(strings.TrimRight(folder, `\/`))
	path = strings.ToLower(path)
	return folder != "" && strings.HasPrefix(path, folder) && len(path) > len(folder) && strings.ContainsRune(`\/`, rune(path[len(folder)]))
}

func internetAddress(content []byte) string {
	for _, line := range strings.Split(string(content), "\n") {
		if name, value, ok := strings.Cut(strings.TrimSpace(line), "="); ok && strings.EqualFold(name, "URL") {
			return value
		}
	}
	return ""
}

func addressIsFor(address, id string) bool {
	if game, ok := strings.CutPrefix(address, "steam://rungameid/"); ok {
		return game == id
	}
	if game, ok := strings.CutPrefix(address, "com.epicgames.launcher://apps/"); ok {
		game, _, _ = strings.Cut(game, "?")
		game, _ = url.PathUnescape(game)
		return game[strings.LastIndex(game, ":")+1:] == id
	}
	return false
}

var steamValue = regexp.MustCompile(`(?m)^\s*"(\w+)"\s+"((?:[^"\\]|\\.)*)"`)

func steamGames(steam string) []installed {
	if steam == "" {
		return nil
	}
	libraries := []string{steam}
	content, _ := os.ReadFile(filepath.Join(steam, "steamapps", "libraryfolders.vdf"))
	for _, match := range steamValue.FindAllStringSubmatch(string(content), -1) {
		if match[1] == "path" {
			libraries = append(libraries, strings.ReplaceAll(match[2], `\\`, `\`))
		}
	}
	var games []installed
	seen := map[string]bool{}
	for _, library := range libraries {
		files, _ := filepath.Glob(filepath.Join(library, "steamapps", "appmanifest_*.acf"))
		for _, file := range files {
			content, _ := os.ReadFile(file)
			values := map[string]string{}
			for _, match := range steamValue.FindAllStringSubmatch(string(content), -1) {
				if _, ok := values[match[1]]; !ok {
					values[match[1]] = match[2]
				}
			}
			id := values["appid"]
			if id == "" || id == "228980" || seen[id] || values["installdir"] == "" { // 228980 is Steam's own runtime
				continue
			}
			seen[id] = true
			games = append(games, installed{id, values["name"], filepath.Join(library, "steamapps", "common", values["installdir"]), "steam://rungameid/" + id})
		}
	}
	sort.Slice(games, func(i, j int) bool { return games[i].name < games[j].name })
	return games
}

func epicGames(folder string) []installed {
	if folder == "" {
		return nil
	}
	var games []installed
	files, _ := filepath.Glob(filepath.Join(folder, "*.item"))
	for _, file := range files {
		var item struct{ AppName, DisplayName, InstallLocation, LaunchExecutable, MainGameAppName string }
		content, _ := os.ReadFile(file)
		if json.Unmarshal(content, &item) != nil || item.LaunchExecutable == "" || item.MainGameAppName != "" && item.MainGameAppName != item.AppName {
			continue // Broken, or an add-on
		}
		games = append(games, installed{item.AppName, item.DisplayName, item.InstallLocation,
			"com.epicgames.launcher://apps/" + url.PathEscape(item.AppName) + "?action=launch&silent=true"})
	}
	return games
}

// shortcutTarget reads the program from a .lnk file. The format is described at
// https://learn.microsoft.com/openspecs/windows_protocols/ms-shllink/
func shortcutTarget(content []byte) string {
	const header, hasList, hasInfo = 76, 1, 2
	if len(content) < header+4 || binary.LittleEndian.Uint32(content) != header {
		return ""
	}
	flags := binary.LittleEndian.Uint32(content[20:])
	rest := content[header:]
	if flags&hasList != 0 {
		size := 2 + int(binary.LittleEndian.Uint16(rest))
		if len(rest) < size {
			return ""
		}
		rest = rest[size:]
	}
	if flags&hasInfo == 0 || len(rest) < 28 {
		return ""
	}
	size := int(binary.LittleEndian.Uint32(rest))
	if size < 28 || size > len(rest) || rest[8]&1 == 0 {
		return ""
	}
	info := rest[:size]
	at := func(field int) []byte {
		if offset := int(binary.LittleEndian.Uint32(info[field:])); offset > 0 && offset < len(info) {
			return info[offset:]
		}
		return nil
	}
	if binary.LittleEndian.Uint32(info[4:]) >= 36 && len(info) >= 36 {
		if wide := at(28); wide != nil {
			var letters []uint16
			for ; len(wide) >= 2 && (wide[0] != 0 || wide[1] != 0); wide = wide[2:] {
				letters = append(letters, binary.LittleEndian.Uint16(wide))
			}
			return string(utf16.Decode(letters))
		}
	}
	text, _, _ := bytes.Cut(at(16), []byte{0})
	return string(text)
}
