package main

import (
	"errors"
	"fmt"
	"log"
	"net/url"
	"path"
	"strings"
	"time"
	"unicode"
)

// Service is something Home Assistant can ask for with more details than a button has. It hears what
// went wrong, so the voice assistant can say it.
type Service struct {
	Name string
	Args []string // Their names. All of them are texts.
	Run  func(args []string) (done string, err error)
}

// A player that was just opened gets this many tries, this far apart, until it has something to play.
const playerOpens = 20

var playerLooks = time.Second

// voiceServices are for voice commands. They only open what the PC lists itself, the websites below,
// and videos of YouTube.
func voiceServices(pc PC, player Player, hands Hands, openAddress func(string) error, comeForward func(), find func(search string, long bool) (Video, error)) []Service {
	return []Service{
		{"open", []string{"name", "search"}, func(args []string) (string, error) {
			name, search := args[0], strings.TrimSpace(args[1])
			var problem error
			comeForward()
			if search == "" {
				app, err := findApp(pc.Programs(), name)
				if err == nil {
					if err = pc.Open(app); err != nil {
						log.Print(err)
						return "", errors.New(app.Name + " couldn't be opened")
					}
					return "Opening " + app.Name, nil
				}
				problem = err
			}
			address := websiteAddress(name, search)
			if address == "" {
				if problem == nil {
					problem = errors.New("Searching doesn't work in " + name)
				}
				return "", problem
			}
			if err := openAddress(address); err != nil {
				log.Print(err)
				return "", errors.New(name + " couldn't be opened")
			}
			return "Opening " + name, nil
		}},
		{"media", []string{"command", "app"}, func(args []string) (string, error) {
			done, err := control(player, args[0], args[1])
			if !errors.Is(err, errNothingPlays) || done != "play" || args[1] == "" {
				return done, err
			}
			app, problem := findApp(pc.Programs(), args[1])
			if problem != nil {
				return "", problem
			}
			comeForward()
			if problem = pc.Open(app); problem != nil {
				log.Print(problem)
				return "", errors.New(app.Name + " couldn't be opened")
			}
			for range playerOpens {
				time.Sleep(playerLooks)
				if done, err = control(player, args[0], args[1]); !errors.Is(err, errNothingPlays) {
					return done, err
				}
			}
			return "", errors.New(app.Name + " is open, but nothing is ready to play in it")
		}},
		{"watch", []string{"search", "kind", "fullscreen"}, func(args []string) (string, error) {
			search := strings.TrimSpace(args[0])
			if search == "" {
				return "", errors.New("say what to watch")
			}
			address, done := websiteAddress("youtube", search), "Opening YouTube"
			video, problem := find(search, args[1] == "long")
			if problem == nil {
				address, done = videoAddress+video.ID, "Playing "+video.Title
				if err := player.Do("pause", ""); err != nil { // Two things at once would be noise
					log.Print(err)
				}
			} else {
				log.Print(problem)
			}
			before := hands.Front().Name
			comeForward()
			if err := openAddress(address); err != nil {
				log.Print(err)
				return "", errors.New("YouTube couldn't be opened")
			}
			if problem == nil && args[2] == "yes" {
				go fillScreen(hands, before)
			}
			return done, nil
		}},
		{"close", []string{"name"}, func(args []string) (string, error) { return closeProgram(hands, args[0]) }},
	}
}

var browsers = map[string]bool{"chrome": true, "msedge": true, "firefox": true, "brave": true, "opera": true, "vivaldi": true}

// closeProgram closes all windows of a program, like their X does, so it can still ask to save. Of a
// browser it only closes the page in front if that was meant.
func closeProgram(hands Hands, name string) (string, error) {
	wanted := plain(name)
	if len(wanted) < 2 {
		return "", errors.New("say what to close")
	}
	var found []Window
	for _, window := range hands.Windows() {
		if isProgramOf(window, wanted) {
			found = append(found, window)
		}
	}
	if len(found) == 0 {
		front := hands.Front()
		if browsers[front.program] && strings.Contains(plain(front.Name), wanted) {
			if err := press(hands, []string{"ctrl", "w"}); err != nil {
				return "", err
			}
			return "Closing the page", nil
		}
		return "", fmt.Errorf("%s isn't open", name) // Not what is open: the assistant doesn't have to know
	}
	for _, window := range found {
		if err := hands.Close(window.ID, false); err != nil {
			return "", err
		}
	}
	return "Closing " + found[0].Name, nil
}

// isProgramOf compares with the file it runs from and with the title, where the program's name comes
// first or last. The title of a browser is that of a page.
func isProgramOf(window Window, wanted string) bool {
	program, title := plain(window.program), plain(window.Name)
	if program != "" && (strings.HasPrefix(program, wanted) || len(program) > 2 && strings.Contains(wanted, program)) {
		return true
	}
	return !browsers[window.program] && (strings.HasPrefix(title, wanted) || strings.HasSuffix(title, wanted))
}

// websites can be opened by name. The second address searches for the words that come after it.
var websites = map[string][2]string{
	"youtube":      {"https://www.youtube.com/", "https://www.youtube.com/results?search_query="},
	"youtubemusic": {"https://music.youtube.com/", "https://music.youtube.com/search?q="},
	"netflix":      {"https://www.netflix.com/", "https://www.netflix.com/search?q="},
	"google":       {"https://www.google.com/", "https://www.google.com/search?q="},
	"hbomax":       {"https://play.hbomax.com/", ""},
	"disney":       {"https://www.disneyplus.com/", ""},
	"primevideo":   {"https://www.primevideo.com/", "https://www.primevideo.com/search?phrase="},
	"twitch":       {"https://www.twitch.tv/", "https://www.twitch.tv/search?term="},
	"spotify":      {"spotify:", "spotify:search:"},
}

func websiteAddress(name, search string) string {
	addresses := websites[plain(name)]
	if search == "" || addresses[1] == "" {
		return addresses[0]
	}
	if letters := []rune(search); len(letters) > 200 {
		search = string(letters[:200])
	}
	return addresses[1] + strings.ReplaceAll(url.QueryEscape(search), "+", "%20")
}

// findApp finds a program by its name, or by a part of the name if only one has that.
func findApp(apps []App, name string) (App, error) {
	wanted := plain(name)
	if wanted == "" {
		return App{}, errors.New("say what to open")
	}
	var found []App
	names := map[string]bool{}
	for _, app := range apps {
		full := plain(app.Name)
		if full == wanted {
			return app, nil
		}
		if strings.Contains(full, wanted) && !names[full] {
			names[full] = true
			found = append(found, app)
		}
	}
	if len(found) == 0 {
		return App{}, fmt.Errorf("there is no program called %s on the PC", name)
	}
	if len(found) > 1 {
		list := []string{}
		for _, app := range found[:min(len(found), 8)] {
			list = append(list, app.Name)
		}
		return App{}, fmt.Errorf("choose one of these names: %s", strings.Join(list, ", "))
	}
	return found[0], nil
}

// isProgram leaves out what the Start menu has besides programs: manuals, websites and uninstallers.
func isProgram(name, id string) bool {
	name, id = strings.ToLower(name), strings.ToLower(id)
	if name == "" || id == "" || strings.HasPrefix(id, "http") || strings.Contains(name, "uninstall") {
		return false
	}
	switch path.Ext(strings.ReplaceAll(id, `\`, "/")) {
	case ".pdf", ".chm", ".txt", ".htm", ".html", ".url", ".ini", ".rtf", ".md":
		return false
	}
	return !strings.HasPrefix(path.Base(strings.ReplaceAll(id, `\`, "/")), "unins")
}

// plain leaves only the letters and digits of a name, in lower case.
func plain(name string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, name)
}
