package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// fake is a reading server whose /sync answers come from syncFn
// (n is the 1-based call number).
type fake struct {
	mu        sync.Mutex
	sinces    []string
	reqs      []string // every request: method and path
	syncFn    func(n int, since string) (int, string)
	histCode  atomic.Int32
	histStall bool // history never answers until the caller gives up
	hist      string
	srv       *httptest.Server
}

func newFake(t *testing.T, syncFn func(n int, since string) (int, string)) *fake {
	f := &fake{syncFn: syncFn, hist: `{"sessions":[{"comic_id":"i1","pages_read":3}]}`}
	f.histCode.Store(200)
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.reqs = append(f.reqs, r.Method+" "+r.URL.Path)
		f.mu.Unlock()
		if r.URL.Path == "/stats/history" {
			if f.histStall {
				<-r.Context().Done()
				return
			}
			if c := f.histCode.Load(); c != 200 {
				w.WriteHeader(int(c))
				return
			}
			w.Write([]byte(f.hist))
			return
		}
		f.mu.Lock()
		f.sinces = append(f.sinces, r.URL.Query().Get("since"))
		n := len(f.sinces)
		f.mu.Unlock()
		code, b := f.syncFn(n, r.URL.Query().Get("since"))
		w.WriteHeader(code)
		w.Write([]byte(b))
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fake) calls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.sinces...)
}

func (f *fake) library() *Library {
	l := NewLibrary(NewClient(f.srv.URL, pw))
	l.wait = time.Minute
	return l
}

// body builds a /sync answer from ready-made JSON fragments.
func body(serverTime int, series, seriesIDs, progress, progressIDs string) string {
	return fmt.Sprintf(`{"server_time":%d,"series":[%s],"progress":[%s],"series_ids":[%s],"progress_ids":[%s]}`,
		serverTime, series, progress, seriesIDs, progressIDs)
}

func ser(id, name, issue string) string {
	return fmt.Sprintf(`{"id":%q,"name":%q,"issues":[{"id":%q,"status":"unread"}]}`, id, name, issue)
}

func prog(comic string, cur, total int) string {
	return fmt.Sprintf(`{"comic_id":%q,"current_page":%d,"total_pages":%d}`, comic, cur, total)
}

func snap(t *testing.T, l *Library) *Snapshot {
	t.Helper()
	s, err := l.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestFirstSyncThenChanges(t *testing.T) {
	f := newFake(t, func(n int, since string) (int, string) {
		return 200, body(1000*n, ser("s1", "A", "i1"), `"s1"`, "", "")
	})
	l := f.library()
	snap(t, l)
	snap(t, l)
	if got := f.calls(); !reflect.DeepEqual(got, []string{"0", "1000"}) {
		t.Fatalf("calls %v", got)
	}
}

func TestProgressChangeWithoutSeriesChange(t *testing.T) {
	f := newFake(t, func(n int, since string) (int, string) {
		if n == 1 {
			return 200, body(1000, ser("s1", "A", "i1"), `"s1"`, "", "")
		}
		return 200, body(2000, "", `"s1"`, prog("i1", 5, 5), `"i1"`)
	})
	l := f.library()
	first := snap(t, l)
	if first.State("i1") != "unread" {
		t.Fatalf("first %s", first.State("i1"))
	}
	second := snap(t, l)
	if second.State("i1") != "finished" || len(second.Series) != 1 {
		t.Fatalf("second %s, %d series", second.State("i1"), len(second.Series))
	}
	// an earlier Snapshot never changes
	if first.State("i1") != "unread" || len(first.Progress) != 0 {
		t.Fatal("first snapshot changed")
	}
}

func TestStates(t *testing.T) {
	f := newFake(t, func(n int, since string) (int, string) {
		return 200, body(1, ser("s1", "A", "i1"), `"s1"`, prog("i2", 2, 9)+","+prog("i3", 9, 9)+","+prog("i4", 12, 9), `"i2","i3","i4"`)
	})
	s := snap(t, f.library())
	for id, want := range map[string]string{"i1": "unread", "i2": "in_progress", "i3": "finished", "i4": "finished"} {
		if got := s.State(id); got != want {
			t.Errorf("%s: %s, want %s", id, got, want)
		}
	}
}

func TestRemovals(t *testing.T) {
	f := newFake(t, func(n int, since string) (int, string) {
		if n == 1 {
			return 200, body(1000, ser("a", "A", "i1")+","+ser("b", "B", "i2"), `"a","b"`, prog("i1", 1, 5)+","+prog("i2", 1, 5), `"i1","i2"`)
		}
		return 200, body(2000, "", `"a"`, "", `"i1"`)
	})
	l := f.library()
	if s := snap(t, l); len(s.Series) != 2 || len(s.Progress) != 2 {
		t.Fatalf("first %d %d", len(s.Series), len(s.Progress))
	}
	s := snap(t, l)
	if len(s.Series) != 1 || s.Series[0].ID != "a" || len(s.Progress) != 1 || s.State("i2") != "unread" {
		t.Fatalf("second %+v %+v", s.Series, s.Progress)
	}
}

func TestIgnoresIssueStatus(t *testing.T) {
	f := newFake(t, func(n int, since string) (int, string) {
		return 200, body(1, ser("s1", "A", "i1"), `"s1"`, prog("i1", 5, 5), `"i1"`)
	})
	if got := snap(t, f.library()).State("i1"); got != "finished" {
		t.Fatalf("got %s", got)
	}
}

func TestSeriesOrderIsStable(t *testing.T) {
	f := newFake(t, func(n int, since string) (int, string) {
		return 200, body(1, ser("2", "Same", "x")+","+ser("1", "Same", "y")+","+ser("0", "Zed", "z")+","+ser("9", "alpha", "w"), `"0","1","2","9"`, "", "")
	})
	var ids []string
	for _, s := range snap(t, f.library()).Series {
		ids = append(ids, s.ID)
	}
	if want := []string{"9", "1", "2", "0"}; !reflect.DeepEqual(ids, want) {
		t.Fatalf("order %v, want %v", ids, want)
	}
}

func TestSlowFirstSync(t *testing.T) {
	release := make(chan struct{})
	f := newFake(t, func(n int, since string) (int, string) {
		<-release
		return 200, body(1000, ser("s1", "A", "i1"), `"s1"`, "", "")
	})
	l := f.library()
	l.wait = 20 * time.Millisecond
	l.Start(context.Background())
	_, err := l.Snapshot(context.Background())
	wantMsg(t, err, msgLoading, f.srv.URL)
	close(release)
	l.wait = time.Minute
	if s := snap(t, l); len(s.Series) != 1 {
		t.Fatalf("series %d", len(s.Series))
	}
	if got := f.calls(); !reflect.DeepEqual(got, []string{"0"}) {
		t.Fatalf("calls %v", got)
	}
}

func TestCancelledCallerReturnsAtOnceAndSyncCarriesOn(t *testing.T) {
	release := make(chan struct{})
	f := newFake(t, func(n int, since string) (int, string) {
		<-release
		return 200, body(1000, ser("s1", "A", "i1"), `"s1"`, "", "")
	})
	l := f.library()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := l.Snapshot(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
	close(release)
	if s := snap(t, l); len(s.Series) != 1 {
		t.Fatalf("series %d", len(s.Series))
	}
	if got := f.calls(); !reflect.DeepEqual(got, []string{"0"}) {
		t.Fatalf("calls %v", got)
	}
}

func TestFailedFirstSyncIsRetried(t *testing.T) {
	f := newFake(t, func(n int, since string) (int, string) {
		if n == 1 {
			return 500, ""
		}
		return 200, body(1000, ser("s1", "A", "i1"), `"s1"`, "", "")
	})
	l := f.library()
	_, err := l.Snapshot(context.Background())
	wantMsg(t, err, msgUnreachable, f.srv.URL)
	snap(t, l)
	if got := f.calls(); !reflect.DeepEqual(got, []string{"0", "0"}) {
		t.Fatalf("calls %v", got)
	}
}

func TestFailedChangeFetchKeepsDataAndSince(t *testing.T) {
	f := newFake(t, func(n int, since string) (int, string) {
		switch n {
		case 1:
			return 200, body(1000, ser("s1", "A", "i1"), `"s1"`, prog("i1", 2, 5), `"i1"`)
		case 2:
			return 500, ""
		}
		return 200, body(3000, "", `"s1"`, "", `"i1"`)
	})
	l := f.library()
	first := snap(t, l)
	if _, err := l.Snapshot(context.Background()); err == nil {
		t.Fatal("want an error")
	}
	third := snap(t, l)
	if got := f.calls(); !reflect.DeepEqual(got, []string{"0", "1000", "1000"}) {
		t.Fatalf("calls %v", got)
	}
	if len(third.Series) != 1 || third.State("i1") != "in_progress" {
		t.Fatalf("third lost data: %+v %s", third.Series, third.State("i1"))
	}
	if len(first.Series) != 1 || first.State("i1") != "in_progress" {
		t.Fatal("first snapshot changed")
	}
}

func TestSyncRunsOnStartContext(t *testing.T) {
	release := make(chan struct{})
	f := newFake(t, func(n int, since string) (int, string) {
		<-release
		return 200, body(1000, ser("s1", "A", "i1"), `"s1"`, "", "")
	})
	t.Cleanup(func() { close(release) }) // runs before the server closes
	l := f.library()
	ctx, cancel := context.WithCancel(context.Background())
	l.Start(ctx)
	cancel()
	if _, err := l.Snapshot(context.Background()); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
}

func TestChangesNotListedAreSkipped(t *testing.T) {
	f := newFake(t, func(n int, since string) (int, string) {
		// s2 and i2 were deleted while the server built its answer
		return 200, body(1, ser("s1", "A", "i1")+","+ser("s2", "B", "i2"), `"s1","s3"`, prog("i1", 5, 5)+","+prog("i2", 1, 5), `"i1"`)
	})
	s := snap(t, f.library())
	if len(s.Series) != 1 || s.Series[0].ID != "s1" || len(s.Progress) != 1 || s.State("i2") != "unread" {
		t.Fatalf("%+v %+v", s.Series, s.Progress)
	}
}

func TestStalledHistoryStillGivesASnapshot(t *testing.T) {
	f := newFake(t, func(n int, since string) (int, string) {
		return 200, body(1, ser("s1", "A", "i1"), `"s1"`, "", "")
	})
	f.histStall = true
	l := f.library()
	l.historyWait = 20 * time.Millisecond
	if s := snap(t, l); !s.HistoryMissing || len(s.Sessions) != 0 || len(s.Series) != 1 {
		t.Fatalf("%+v", s)
	}
}

func TestDropsOffMidSession(t *testing.T) {
	f := newFake(t, func(n int, since string) (int, string) {
		return 200, body(1000, ser("s1", "A", "i1"), `"s1"`, "", "")
	})
	l := f.library()
	snap(t, l)
	f.srv.Close()
	s, err := l.Snapshot(context.Background())
	if s != nil {
		t.Fatal("answered from old data")
	}
	wantMsg(t, err, msgUnreachable, f.srv.URL)
}

func TestHistoryFailure(t *testing.T) {
	f := newFake(t, func(n int, since string) (int, string) {
		return 200, body(1, ser("s1", "A", "i1"), `"s1"`, "", "")
	})
	l := f.library()
	if s := snap(t, l); s.HistoryMissing || len(s.Sessions) != 1 {
		t.Fatalf("%+v", s)
	}
	f.histCode.Store(500)
	if s := snap(t, l); !s.HistoryMissing || len(s.Sessions) != 0 || len(s.Series) != 1 {
		t.Fatalf("%+v", s)
	}
}

func TestConcurrentSnapshots(t *testing.T) {
	const n = 10
	var inflight, max atomic.Int32
	release := make(chan struct{})
	f := newFake(t, func(call int, since string) (int, string) {
		cur := inflight.Add(1)
		defer inflight.Add(-1)
		for m := max.Load(); cur > m && !max.CompareAndSwap(m, cur); m = max.Load() {
		}
		if call == 1 {
			<-release
		}
		return 200, body(1000*call, ser("s1", "A", "i1"), `"s1"`, "", "")
	})
	l := f.library()
	var launched, done sync.WaitGroup
	launched.Add(n)
	done.Add(n)
	for range n {
		go func() {
			defer done.Done()
			launched.Done()
			if _, err := l.Snapshot(context.Background()); err != nil {
				t.Error(err)
			}
		}()
	}
	launched.Wait()
	close(release)
	done.Wait()
	if max.Load() != 1 {
		t.Fatalf("%d syncs at once", max.Load())
	}
}
