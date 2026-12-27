package main

import (
	"errors"
	"strings"
	"testing"
	"time"
)

const foundPage = `<html><script>var ytInitialData = {"contents":{"list":[
{"adSlotRenderer":{"title":"Buy this"}},
{"videoRenderer":{"videoId":"aaaaaaaaaaa","title":{"runs":[{"text":"Cozy "},{"text":"Fireplace"}]},"lengthText":{"simpleText":"3:00:10"},"viewCountText":{"simpleText":"2,345,678 views"},"badges":[{"metadataBadgeRenderer":{"label":"4K"}}]}},
{"shelf":{"items":[{"videoRenderer":{"videoId":"bbbbbbbbbbb","title":{"simpleText":"Fireplace in 30 seconds"},"lengthText":{"simpleText":"0:30"},"viewCountText":{"simpleText":"99,000,000 views"}}}]}},
{"videoRenderer":{"videoId":"ccccccccccc","title":{"simpleText":"Fireplace live"},"viewCountText":{"runs":[{"text":"1,820"},{"text":" watching"}]}}},
{"videoRenderer":{"videoId":"ddddddddddd","title":{"simpleText":"Fireplace, soon"},"viewCountText":{"simpleText":"12 waiting"}}},
{"videoRenderer":{"videoId":"../../../ab","title":{"simpleText":"Not a video"},"lengthText":{"simpleText":"5:00"}}},
{"videoRenderer":{"videoId":"eeeeeeeeeee","title":{"simpleText":"How to light a fireplace"},"lengthText":{"simpleText":"8:20"},"viewCountText":{"simpleText":"1,500,000 views"}}}
]}};</script></html>`

func TestVideos(t *testing.T) {
	videos := videosIn([]byte(foundPage))
	ids := ""
	for _, video := range videos {
		ids += video.ID[:1]
	}
	if ids != "abce" {
		t.Fatal("found", ids)
	}
	if v := videos[0]; v.Title != "Cozy Fireplace" || v.Length != 3*time.Hour+10*time.Second || v.Views != 2345678 || !v.Sharp {
		t.Errorf("%+v", v)
	}
	for _, test := range []struct {
		search string
		long   bool
		id     string
	}{{"fireplace", true, "a"}, {"how to light a fireplace", false, "e"}} {
		if best, ok := bestVideo(videos, test.search, test.long); !ok || best.ID[:1] != test.id {
			t.Errorf("%+v: %+v", test, best)
		}
	}
	if videosIn([]byte("<html>Before you continue</html>")) != nil || videosIn([]byte("var ytInitialData = {")) != nil {
		t.Error("found something on an empty page")
	}
	if _, ok := bestVideo(nil, "x", true); ok {
		t.Error("the best of nothing")
	}
}

func TestWatch(t *testing.T) {
	address, asked := "", ""
	var problem error
	p := &pretendPlayer{}
	p.State()
	find := func(search string, long bool) (Video, error) {
		asked = search
		if long {
			asked += " long"
		}
		return Video{ID: "aaaaaaaaaaa", Title: "Cozy Fireplace"}, problem
	}
	watch := voiceServices(&appsOnly{}, p, pretendHands{}, func(a string) error { address = a; return nil }, func() {}, find)[2]
	if watch.Name != "watch" || len(watch.Args) != 3 {
		t.Fatal(watch)
	}
	done, err := watch.Run([]string{" fireplace ", "long", ""})
	if err != nil || done != "Playing Cozy Fireplace" || address != videoAddress+"aaaaaaaaaaa" || asked != "fireplace long" || p.state.Status != playerPaused {
		t.Error(done, err, address, asked, p.state)
	}
	problem = errors.New("no internet")
	if done, err = watch.Run([]string{"lo-fi", "", "yes"}); err != nil || done != "Opening YouTube" || address != "https://www.youtube.com/results?search_query=lo-fi" {
		t.Error(done, err, address)
	}
	address = ""
	if _, err = watch.Run([]string{" ", "", ""}); err == nil || address != "" {
		t.Error("watches nothing", address)
	}
}

// screen shows these windows one after the other, each for one look. F fills the screen if it works.
type screen struct {
	pretendHands
	shows []string
	works bool
	full  bool
	keys  string
}

func (s *screen) Front() Window {
	name := s.shows[0]
	if len(s.shows) > 1 {
		s.shows = s.shows[1:]
	}
	return Window{ID: "1", Name: name, full: s.full}
}

func (s *screen) Key(name string, down bool) error {
	if down {
		s.keys += name
		s.full = s.full != s.works
	}
	return nil
}

func TestFillScreen(t *testing.T) {
	videoLooks, videoListens, videoFills = time.Microsecond, time.Microsecond, time.Microsecond
	const other, video = "Other - YouTube - Google Chrome", "Cozy Fireplace - YouTube - Google Chrome"
	for _, test := range []struct {
		shows string
		works bool
		keys  string
	}{
		{"Desktop|New Tab - Google Chrome|" + video, true, "f"},
		{other + "|" + other + "|" + video, true, "f"},
		{video, false, "fff"},
		{other, true, ""},
		{"Desktop", true, ""},
		{"YouTube - Google Chrome|" + video + "|(2) " + video, true, "f"},
		{video + "|" + video + "|Notepad", false, "f"},
	} {
		s := &screen{shows: strings.Split(test.shows, "|"), works: test.works}
		if fillScreen(s, other); s.keys != test.keys {
			t.Errorf("%+v: pressed %q", test, s.keys)
		}
	}
}
