package mcpserver

import (
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/rthaines211/gutter-server/server/admin"
	"github.com/rthaines211/gutter-server/store"
)

const (
	warn1 = "May rewrite 1 comic file. Undo won't restore it."
	warn2 = "May rewrite 2 comic files. Undo won't restore them."
)

// openMatches connects to a tool server for f. on turns the match switch on or
// off; dir is the folder that holds it.
func openMatches(t *testing.T, f *fake) (cs *mcp.ClientSession, on func(bool), dir string) {
	t.Helper()
	dir = t.TempDir()
	file := filepath.Join(dir, "allow-matches")
	on = func(v bool) {
		var err error
		if v {
			err = os.WriteFile(file, nil, 0o600)
		} else {
			err = os.Remove(file)
		}
		if err != nil {
			t.Error(err)
		}
	}
	return connect(t, NewServer(Config{URL: f.srv.URL, Password: pw, Dir: dir}, f.library())), on, dir
}

// waiting has a series with a guess (a), one without (b), a folder of separate
// books (c), one whose guess can't be looked up (d) and one that isn't waiting (e).
func waiting(t *testing.T) *fake {
	var s shelf
	s.add("a", "Finale", 2).Year = 2026
	s.add("b", "Nice House", 1).Year = 2026
	s.add("c", "Trades", 2)
	s.add("d", "Lost", 1)
	s.add("e", "Done", 1)
	f := s.serve(t)
	f.review = []admin.ReviewItem{
		{SeriesID: "a", Name: "Finale", State: store.MatchStateHighConfidence, GuessVolumeID: "10", GuessSource: "comicvine",
			GuessName: "Ultimate Universe: Finale", GuessYear: "2026", GuessPublisher: "Marvel", GuessIssueCount: 2},
		{SeriesID: "b", State: store.MatchStateNoMatch},
		{SeriesID: "c", State: store.MatchStateCollection},
		{SeriesID: "d", State: store.MatchStateAmbiguous},
	}
	f.hits = map[string][]admin.VolumeHit{"nice house": {
		{Source: "comicvine", VolumeID: "20", Name: "The Nice House", Year: "2024", Publisher: "DC", IssueCount: 1},
		{Source: "gcd", VolumeID: "10", Name: "The Nice House", Year: "2024", Publisher: "DC", IssueCount: 1},
	}}
	return f
}

func saveA() map[string]any {
	return map[string]any{"series_id": "a", "series_name": "Finale (2026)", "match_id": "comicvine:10",
		"match": "Ultimate Universe: Finale (2026), Marvel, 2 issues", "found_with": "server's guess", "file_warning": warn2}
}

func saveB() map[string]any {
	return map[string]any{"series_id": "b", "series_name": "Nice House (2026)", "match_id": "gcd:10",
		"match": "The Nice House (2024), DC, 1 issue", "found_with": "nice house", "file_warning": warn1}
}

func with(args map[string]any, key string, value any) map[string]any {
	args = maps.Clone(args)
	args[key] = value
	return args
}

func wantNotSaved(t *testing.T, cs *mcp.ClientSession, args map[string]any, want string) {
	t.Helper()
	if text, isErr := callRaw(t, cs, "save_match", args); !isErr || text != want {
		t.Errorf("%v:\ngot  %v %q\nwant %q", args, isErr, text, want)
	}
}

// posts counts the saves sent, stored or not.
func (f *fake) posts() (n int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, r := range f.reqs {
		if strings.HasPrefix(r, "POST") {
			n++
		}
	}
	return n
}

func TestSeriesToMatch(t *testing.T) {
	f := waiting(t)
	f.review = append(f.review, admin.ReviewItem{SeriesID: "gone", State: store.MatchStateNoMatch})
	cs, _, _ := openMatches(t, f)
	got := call[waitingOut](t, cs, "series_to_match", nil)
	want := waitingOut{Count: 4, Series: []waitingSeries{
		{ID: "a", Name: "Finale (2026)", Files: []string{"Finale 001.cbz", "Finale 002.cbz"}, FileWarning: warn2, State: "likely",
			Guess: &matchInfo{ID: "comicvine:10", Match: "Ultimate Universe: Finale (2026), Marvel, 2 issues", Name: "Ultimate Universe: Finale",
				Year: "2026", Publisher: "Marvel", IssueCount: 2, Source: "comicvine"}},
		{ID: "b", Name: "Nice House (2026)", Files: []string{"Nice House 001.cbz"}, FileWarning: warn1, State: "no_match"},
		{ID: "c", Name: "Trades", Files: []string{"Trades 001.cbz", "Trades 002.cbz"}, FileWarning: warn2, State: "collection"},
		{ID: "d", Name: "Lost", Files: []string{"Lost 001.cbz"}, FileWarning: warn1, State: "unsure"},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
	if text, _ := callRaw(t, cs, "series_to_match", nil); strings.Contains(text, "/Volumes") || strings.Contains(text, "/cover") {
		t.Errorf("holds a path: %s", text)
	}
}

func TestSeriesToMatchIsCapped(t *testing.T) {
	var s shelf
	var items []admin.ReviewItem
	for i := range 60 {
		id := fmt.Sprintf("s%02d", i)
		s.add(id, id, 30)
		items = append(items, admin.ReviewItem{SeriesID: id, State: store.MatchStateNoMatch})
	}
	f := s.serve(t)
	f.review = items
	cs, _, _ := openMatches(t, f)
	got := call[waitingOut](t, cs, "series_to_match", nil)
	if got.Count != 60 || len(got.Series) != 50 || len(got.Series[0].Files) != 20 {
		t.Errorf("count %d, %d series, %d files", got.Count, len(got.Series), len(got.Series[0].Files))
	}
	if w := got.Series[0].FileWarning; w != "May rewrite 30 comic files. Undo won't restore them." {
		t.Errorf("warning %q", w)
	}
}

func TestMatchLabel(t *testing.T) {
	for want, m := range map[string]matchInfo{
		"A (2026), DC, 2 issues": {Name: "A", Year: "2026", Publisher: "DC", IssueCount: 2},
		"A, 1 issue":             {Name: "A", IssueCount: 1},
		"A":                      {Name: "A"},
	} {
		if got := matchLabel(m); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

func TestSearchSaysMore(t *testing.T) {
	f := waiting(t)
	for i := range 25 {
		f.hits["batman"] = append(f.hits["batman"], admin.VolumeHit{Source: "gcd", VolumeID: fmt.Sprint(i), Name: "Batman"})
	}
	cs, _, _ := openMatches(t, f)
	if got := call[searchOut](t, cs, "search_matches", map[string]any{"words": " batman "}); !got.More || len(got.Matches) != 25 || got.Matches[3].ID != "gcd:3" {
		t.Errorf("got %+v", got)
	}
	if got := call[searchOut](t, cs, "search_matches", map[string]any{"words": "nice house"}); got.More || len(got.Matches) != 2 {
		t.Errorf("got %+v", got)
	}
}

func TestSave(t *testing.T) {
	for want, args := range map[string]map[string]any{"a comicvine 10": saveA(), "b gcd 10": saveB()} {
		f := waiting(t)
		cs, on, _ := openMatches(t, f)
		on(true)
		got := call[saveOut](t, cs, "save_match", args)
		if got != (saveOut{Series: args["series_name"].(string), Match: args["match"].(string)}) {
			t.Errorf("answer %+v", got)
		}
		if !slices.Equal(f.saved, []string{want}) {
			t.Errorf("saved %v, want %s", f.saved, want)
		}
	}
}

func TestSaveNeedsTheSwitch(t *testing.T) {
	f := waiting(t)
	noDir := connect(t, NewServer(Config{URL: f.srv.URL, Password: pw}, f.library()))
	wantNotSaved(t, noDir, saveA(), msgMatchesOff)
	cs, on, dir := openMatches(t, f)
	if err := os.WriteFile(filepath.Join(dir, "allow-queues"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	wantNotSaved(t, cs, saveA(), msgMatchesOff)
	on(true)
	call[saveOut](t, cs, "save_match", saveA())
	on(false)
	wantNotSaved(t, cs, saveB(), msgMatchesOff)
	if n := f.posts(); n != 1 {
		t.Errorf("%d saves", n)
	}
	// Nor does this switch open the queues.
	on(true)
	if err := os.Remove(filepath.Join(dir, "allow-queues")); err != nil {
		t.Fatal(err)
	}
	wantRefused(t, cs, addArgs("a", "Finale (2026)", "From Claude"), msgQueuesOff)
}

func TestSaveRefusals(t *testing.T) {
	f := waiting(t)
	cs, on, _ := openMatches(t, f)
	on(true)
	const guessB = "The Nice House (2024), DC, 1 issue"
	for _, c := range []struct {
		args map[string]any
		want string
	}{
		{with(saveA(), "series_id", "x"), msgNoSeries},
		{with(saveA(), "series_name", "Nice House (2026)"), "That id is Finale (2026). Nothing was saved."},
		{with(saveA(), "file_warning", warn1), "The file warning should be: " + warn2 + " Nothing was saved."},
		{with(saveA(), "file_warning", ""), "The file warning should be: " + warn2 + " Nothing was saved."},
		{with(saveA(), "match_id", "gcd:10"), msgOtherGuess},
		{with(saveA(), "match_id", "comicvine:11"), msgOtherGuess},
		{with(saveA(), "match_id", ""), msgOtherGuess},
		{with(saveA(), "found_with", "ultimate finale"), "This match is the server's guess, so found_with should be: server's guess. Nothing was saved."},
		{with(saveA(), "match", "Finale (1999)"), "That match is Ultimate Universe: Finale (2026), Marvel, 2 issues. Nothing was saved."},
		{with(saveB(), "match_id", "comicvine:10"), msgNotFound},
		{with(saveB(), "match_id", "10"), msgNotFound},
		{with(saveB(), "found_with", "server's guess"), msgNotFound},
		{with(saveB(), "found_with", " "), msgNotFound},
		{with(saveB(), "match", "The Nice House"), "That match is " + guessB + ". Nothing was saved."},
		{map[string]any{"series_id": "c", "series_name": "Trades", "match_id": "gcd:10", "match": guessB, "found_with": "nice house", "file_warning": warn2}, msgNoPick},
		{map[string]any{"series_id": "d", "series_name": "Lost", "match_id": "gcd:10", "match": guessB, "found_with": "nice house", "file_warning": warn1}, msgNoPick},
		{map[string]any{"series_id": "e", "series_name": "Done", "match_id": "gcd:10", "match": guessB, "found_with": "nice house", "file_warning": warn1}, msgNotWaiting},
	} {
		wantNotSaved(t, cs, c.args, c.want)
	}
	// The prompt shows what Claude sends, so all of it has to be there.
	for key := range saveA() {
		args := saveA()
		delete(args, key)
		if text, isErr := callRaw(t, cs, "save_match", args); !isErr || !strings.Contains(text, key) {
			t.Errorf("without %s: %v %q", key, isErr, text)
		}
	}
	if n := f.posts(); n != 0 {
		t.Errorf("%d saves", n)
	}
}

func TestGuessChanged(t *testing.T) {
	f := waiting(t)
	cs, on, _ := openMatches(t, f)
	on(true)
	call[waitingOut](t, cs, "series_to_match", nil)
	f.mu.Lock()
	f.review[0].GuessVolumeID = "99"
	f.mu.Unlock()
	wantNotSaved(t, cs, saveA(), msgOtherGuess)
	if n := f.posts(); n != 0 {
		t.Errorf("%d saves", n)
	}
}

func TestMatchSwitchOffDuringSync(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	f := waiting(t)
	answer := f.syncFn
	f.syncFn = func(n int, since string) (int, string) {
		close(started)
		<-release
		return answer(n, since)
	}
	cs, on, _ := openMatches(t, f)
	on(true)
	go func() {
		<-started
		on(false)
		close(release)
	}()
	wantNotSaved(t, cs, saveA(), msgMatchesOff)
	if n := f.posts(); n != 0 {
		t.Errorf("%d saves", n)
	}
}

func TestSaveUnsure(t *testing.T) {
	for name, h := range map[string]http.HandlerFunc{
		"still waiting": func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) },
		"cut":           func(w http.ResponseWriter, r *http.Request) { panic(http.ErrAbortHandler) },
	} {
		t.Run(name, func(t *testing.T) {
			f := waiting(t)
			f.onSave = h
			cs, on, _ := openMatches(t, f)
			on(true)
			wantNotSaved(t, cs, saveA(), msgMatchUnsure)
		})
	}
}

// Servers from before the pick was checked confirm a match that has none of the
// issues, or another match than the one asked for.
func TestSaveWithoutItsDetails(t *testing.T) {
	for name, set := range map[string]func(*fake){
		"no details":      func(f *fake) { f.noDetails = true },
		"another match's": func(f *fake) { f.details = map[string]int{"b": 1999}; f.noDetails = true },
	} {
		t.Run(name, func(t *testing.T) {
			f := waiting(t)
			set(f)
			cs, on, _ := openMatches(t, f)
			on(true)
			wantNotSaved(t, cs, saveB(), msgNoDetails)
			if n := f.posts(); n != 1 {
				t.Errorf("%d saves", n)
			}
		})
	}
}
