package server

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/rthaines211/local-comic-server/store"
)

type sourceJSON struct {
	Path        string `json:"path"`
	Online      bool   `json:"online"`
	Writable    bool   `json:"writable"`
	SeriesCount int    `json:"series_count"`
}

func getSources(t *testing.T, srv *Server) []sourceJSON {
	t.Helper()
	rec := httptest.NewRecorder()
	srv.HandleSources(rec, httptest.NewRequest("GET", "/sources", nil))
	if rec.Code != 200 {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var out []sourceJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestSourcesReportsState(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	srv := newTestServer(t)
	rw, ro := t.TempDir(), t.TempDir()
	srv.ComicDirs = []string{rw, ro}
	store.SetLibraryRoots(srv.ComicDirs)
	t.Cleanup(func() { store.SetLibraryRoots(nil) })
	if err := srv.Store.UpsertSeries(store.Series{ID: "s1", Name: "A", FolderPath: filepath.Join(rw, "A")}); err != nil {
		t.Fatal(err)
	}
	os.Chmod(ro, 0o555)
	t.Cleanup(func() { os.Chmod(ro, 0o755) })

	got := getSources(t, srv)
	if len(got) != 2 {
		t.Fatalf("want 2 sources, got %+v", got)
	}
	if g := got[0]; g.Path != rw || !g.Online || !g.Writable || g.SeriesCount != 1 {
		t.Errorf("rw source wrong: %+v", g)
	}
	if g := got[1]; g.Path != ro || !g.Online || g.Writable || g.SeriesCount != 0 {
		t.Errorf("ro source wrong: %+v", g)
	}
}

func TestSourcesOfflineRoot(t *testing.T) {
	srv := newTestServer(t)
	srv.ComicDirs = []string{"/nonexistent-root"}
	store.SetLibraryRoots(nil) // exercise the ComicDirs fallback whatever ran before
	t.Cleanup(func() { store.SetLibraryRoots(nil) })
	got := getSources(t, srv)
	if len(got) != 1 || got[0].Online || got[0].Writable {
		t.Fatalf("want one offline unwritable source, got %+v", got)
	}
}

func TestSourcesFollowsLiveRoots(t *testing.T) {
	srv := newTestServer(t)
	old := srv.ComicDirs
	store.SetLibraryRoots(old)
	t.Cleanup(func() { store.SetLibraryRoots(nil) })
	a, b := t.TempDir(), t.TempDir()
	store.SetLibraryRoots([]string{b, a}) // changed after the server was built
	got := getSources(t, srv)
	if len(got) != 2 || got[0].Path != b || got[1].Path != a {
		t.Fatalf("want [%s %s], got %+v", b, a, got)
	}
}
