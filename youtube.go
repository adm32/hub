package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log"
	"maps"
	"math"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// Video is one that YouTube found.
type Video struct {
	ID, Title string
	Length    time.Duration // 0 while it is live
	Views     float64
	Sharp     bool // 4K or better
}

const videoAddress = "https://www.youtube.com/watch?v="

var (
	videoID = regexp.MustCompile(`^[\w-]{11}$`)
	webPage = http.Client{Timeout: 8 * time.Second}
)

// findVideo is the best video for these words. A long one is for the background: a fireplace, rain,
// a playlist.
func findVideo(search string, long bool) (Video, error) {
	request, err := http.NewRequest("GET", websiteAddress("youtube", search)+"&hl=en", nil)
	if err != nil {
		return Video{}, err
	}
	// The page that a browser gets, without the question about cookies
	request.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/143.0.0.0 Safari/537.36")
	request.Header.Set("Accept-Language", "en")
	request.Header.Set("Cookie", "SOCS=CAI")
	response, err := webPage.Do(request)
	if err != nil {
		return Video{}, err
	}
	defer response.Body.Close()
	page, err := io.ReadAll(io.LimitReader(response.Body, 8<<20))
	if err != nil {
		return Video{}, err
	}
	if video, ok := bestVideo(videosIn(page), search, long); ok {
		return video, nil
	}
	return Video{}, errors.New("YouTube's page has no videos: " + response.Status)
}

type shownText struct {
	SimpleText string
	Runs       []struct{ Text string }
}

func (t shownText) String() string {
	text := t.SimpleText
	for _, run := range t.Runs {
		text += run.Text
	}
	return text
}

// videosIn are the videos of YouTube's page with search results, in its order.
func videosIn(page []byte) (videos []Video) {
	_, data, found := bytes.Cut(page, []byte("var ytInitialData = "))
	var all any
	if !found || json.NewDecoder(bytes.NewReader(data)).Decode(&all) != nil {
		return nil
	}
	var look func(any)
	look = func(part any) {
		switch part := part.(type) {
		case []any:
			for _, one := range part {
				look(one)
			}
		case map[string]any:
			if one, ok := part["videoRenderer"]; ok {
				if video, ok := videoFrom(one); ok {
					videos = append(videos, video)
				}
				return
			}
			for _, name := range slices.Sorted(maps.Keys(part)) {
				look(part[name])
			}
		}
	}
	look(all)
	return videos
}

func videoFrom(one any) (Video, bool) {
	var shown struct {
		VideoID                          string
		Title, LengthText, ViewCountText shownText
		Badges                           []struct {
			MetadataBadgeRenderer struct{ Label string }
		}
	}
	text, err := json.Marshal(one)
	if err != nil || json.Unmarshal(text, &shown) != nil || !videoID.MatchString(shown.VideoID) {
		return Video{}, false
	}
	views := shown.ViewCountText.String()
	video := Video{ID: shown.VideoID, Title: shown.Title.String()}
	video.Views, _ = strconv.ParseFloat(strings.Map(func(r rune) rune {
		if r < '0' || r > '9' {
			return -1
		}
		return r
	}, views), 64)
	for part := range strings.SplitSeq(shown.LengthText.String(), ":") {
		n, _ := strconv.Atoi(part)
		video.Length = video.Length*60 + time.Duration(n)*time.Second
	}
	for _, badge := range shown.Badges {
		label := badge.MetadataBadgeRenderer.Label
		video.Sharp = video.Sharp || label == "4K" || label == "8K"
	}
	// Without a length it is live now, or it hasn't begun yet
	return video, video.Length > 0 || strings.Contains(views, "watching")
}

func bestVideo(videos []Video, search string, long bool) (best Video, found bool) {
	most := 0.0
	for place, video := range videos {
		if worth := video.worth(place, search, long); !found || worth > most {
			best, most, found = video, worth, true
		}
	}
	return best, found
}

// worth says how good a video is: many people watched it, its title has the words, it is sharp, and
// YouTube has it near the top.
func (v Video) worth(place int, search string, long bool) float64 {
	worth := math.Log10(v.Views+1) - 0.15*float64(place)
	if v.Sharp {
		worth += 0.7
	}
	title, words := wordsOf(v.Title), wordsOf(search)
	for _, word := range words {
		start := string([]rune(word)[:min(5, len([]rune(word)))])
		if slices.ContainsFunc(title, func(w string) bool { return strings.HasPrefix(w, start) }) {
			worth += 2 / float64(len(words))
		}
	}
	switch {
	case !long && v.Length == 0:
		worth -= 2
	case !long && v.Length <= time.Minute:
		worth -= 3
	case long && v.Length == 0:
		worth--
	case long && v.Length >= time.Hour:
		worth += 1.5
	case long && v.Length < 20*time.Minute:
		worth -= 3
	}
	if name := strings.ToLower(v.Title); long && (strings.Contains(name, "no ads") || strings.Contains(name, "ad free") || strings.Contains(name, "ad-free")) {
		worth++
	}
	return worth
}

func wordsOf(text string) []string {
	return strings.FieldsFunc(strings.ToLower(text), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
}

// How often to look whether the video is there, how long its page needs until it listens to keys, and
// how long until it fills the screen.
var videoLooks, videoListens, videoFills = 500 * time.Millisecond, 2 * time.Second, 2 * time.Second

// fillScreen presses F in the video that is just opening, YouTube's key for the full screen. It only
// does that while a page of YouTube is in front that wasn't there before.
func fillScreen(hands Hands, before string) {
	pressed := 0
	for range 40 {
		time.Sleep(videoLooks)
		window := hands.Front()
		if window.Name == before || !strings.Contains(window.Name, " - YouTube") {
			if pressed > 0 {
				return // Someone does something else already
			}
			continue
		}
		if window.full {
			return
		}
		if pressed == 0 {
			time.Sleep(videoListens)
			if hands.Front() != window {
				continue // The page is still changing
			}
		}
		if pressed++; pressed > 3 {
			return
		}
		for _, down := range []bool{true, false} {
			if err := hands.Key("f", down); err != nil {
				log.Print(err)
				return
			}
		}
		time.Sleep(videoFills)
	}
}
