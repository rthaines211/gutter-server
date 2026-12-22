package server

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rthaines211/gutter-server/store"
)

// declareOffline marks dirs as -offline folders for this test.
func declareOffline(t *testing.T, dirs ...string) {
	t.Helper()
	store.SetOfflineRoots(dirs)
	t.Cleanup(func() { store.SetOfflineRoots(nil) })
}

func addComics(t *testing.T, root string, rels ...string) {
	t.Helper()
	for _, rel := range rels {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
			t.Fatal(err)
		}
		createTestCBZ(t, p, "", "", "")
	}
}

// addUserRows gives every issue a match and a progress row, the data a wrong
// prune or a replaced issue list would lose.
func addUserRows(t *testing.T, st *store.Store) {
	t.Helper()
	for _, q := range []string{
		`INSERT OR IGNORE INTO reading_progress(comic_id, current_page, total_pages) SELECT id, 3, 20 FROM issues`,
		`INSERT OR IGNORE INTO issue_match(issue_id, source, upstream_id, state) SELECT id, 'comicvine', '1', 'confirmed' FROM issues`,
	} {
		if _, err := st.DB().Exec(q); err != nil {
			t.Fatal(err)
		}
	}
}

// wantRows checks a series still has n issues, each with its match and progress.
func wantRows(t *testing.T, st *store.Store, id string, n int) {
	t.Helper()
	if _, err := st.GetSeries(id); err != nil {
		t.Errorf("series %s: %v", id, err)
	}
	for _, q := range []string{
		`SELECT COUNT(*) FROM issues WHERE series_id = ?`,
		`SELECT COUNT(*) FROM issues i JOIN issue_match m ON m.issue_id = i.id WHERE i.series_id = ?`,
		`SELECT COUNT(*) FROM issues i JOIN reading_progress p ON p.comic_id = i.id WHERE i.series_id = ?`,
	} {
		var got int
		if err := st.DB().QueryRow(q, id).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != n {
			t.Errorf("series %s: %d rows, want %d (%s)", id, got, n, q)
		}
	}
}

func wantGone(t *testing.T, st *store.Store, id string) {
	t.Helper()
	if _, err := st.GetSeries(id); err == nil {
		t.Errorf("series %s was not pruned", id)
	}
}

// twoFolders scans a (Alpha, Gone) and b (Beta, two issues) and adds user rows.
func twoFolders(t *testing.T) (srv *Server, a, b string) {
	t.Helper()
	a, b = t.TempDir(), t.TempDir()
	addComics(t, a, "Alpha/Alpha 001.cbz", "Gone/Gone 001.cbz")
	addComics(t, b, "Beta/Beta 001.cbz", "Beta/Beta 002.cbz")
	srv = newTestServer(t)
	srv.ComicDirs = []string{a, b}
	t.Cleanup(func() { store.SetLibraryRoots(nil) })
	scanAgain(t, srv, a, b)
	addUserRows(t, srv.Store)
	wantRows(t, srv.Store, "beta", 2)
	return srv, a, b
}

func TestScanOfflineFolderKeepsItsRows(t *testing.T) {
	for _, state := range []string{"missing", "empty", "stray files"} {
		t.Run(state, func(t *testing.T) {
			srv, a, b := twoFolders(t)
			if err := os.RemoveAll(b); err != nil {
				t.Fatal(err)
			}
			switch state {
			case "empty":
				os.MkdirAll(b, 0755)
			case "stray files": // something wrote into the leftover mount point
				addComics(t, b, "Beta/Beta 003.cbz")
			}
			declareOffline(t, b)
			addComics(t, a, "New/New 001.cbz")
			os.RemoveAll(filepath.Join(a, "Gone"))

			scanAgain(t, srv, a, b)

			if _, err := srv.Store.GetSeries("new"); err != nil {
				t.Errorf("new series in the online folder: %v", err)
			}
			wantRows(t, srv.Store, "alpha", 1)
			wantRows(t, srv.Store, "beta", 2)
			wantGone(t, srv.Store, "gone")
		})
	}
}

// Ids are root-relative, so the online folder can hold the same id. The row
// stays the offline folder's.
func TestScanOfflineFolderKeepsSharedID(t *testing.T) {
	srv, a, b := twoFolders(t)
	os.RemoveAll(b)
	declareOffline(t, b)
	addComics(t, a, "Beta/Beta 009.cbz")

	scanAgain(t, srv, a, b)

	wantRows(t, srv.Store, "beta", 2)
	if s, err := srv.Store.GetSeries("beta"); err != nil || s.FolderPath != filepath.Join(b, "Beta") {
		t.Errorf("series re-pointed: %+v, %v", s, err)
	}
}

func TestScanPrunesFolderRemovedFromSettings(t *testing.T) {
	srv, a, b := twoFolders(t)
	c := t.TempDir()
	addComics(t, c, "Gamma/Gamma 001.cbz")
	scanAgain(t, srv, a, b, c)
	os.RemoveAll(b)
	declareOffline(t, b)

	scanAgain(t, srv, a, b) // c removed

	wantGone(t, srv.Store, "gamma")
	wantRows(t, srv.Store, "beta", 2)
}

// An offline path spelled differently from the one the rows were stored
// under covers nothing. The orphaned rows may be its: keep them.
func TestScanOfflinePathMatchingNoRowsPrunesNoOrphans(t *testing.T) {
	srv, a, _ := twoFolders(t)
	other := filepath.Join(t.TempDir(), "Comics-1")
	declareOffline(t, other)
	os.RemoveAll(filepath.Join(a, "Gone"))

	scanAgain(t, srv, a, other)

	wantRows(t, srv.Store, "beta", 2)
	wantGone(t, srv.Store, "gone") // under a: really deleted
}

func TestScanAllFoldersOffline(t *testing.T) {
	srv, a, b := twoFolders(t)
	declareOffline(t, a, b)
	os.RemoveAll(a)
	os.RemoveAll(b)
	scanAgain(t, srv, a, b)
	wantRows(t, srv.Store, "alpha", 1)
	wantRows(t, srv.Store, "beta", 2)
}

// Not declared offline: today's behaviour, abort and prune nothing.
func TestScanUndeclaredMissingFolderAborts(t *testing.T) {
	srv, a, b := twoFolders(t)
	os.RemoveAll(b)
	os.RemoveAll(filepath.Join(a, "Gone"))
	if err := ScanLibrary([]string{a, b}, srv.Store, t.TempDir(), nil); err == nil {
		t.Error("expected the scan to abort")
	}
	wantRows(t, srv.Store, "beta", 2)
	wantRows(t, srv.Store, "gone", 1)
}

// serveOffline is twoFolders with b declared offline and its mount point left
// behind holding the files, so any handler that opens b is caught.
func serveOffline(t *testing.T) (srv *Server, h http.Handler, a, b string) {
	t.Helper()
	srv, a, b = twoFolders(t)
	srv.CoverDir = t.TempDir()
	declareOffline(t, b)
	return srv, srv.NewRouter(), a, b
}

func get(h http.Handler, path string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
	return rec
}

func TestOfflineFolderPagesAreAnError(t *testing.T) {
	_, h, _, _ := serveOffline(t)
	if rec := get(h, "/comics/"+store.PathToID("Alpha/Alpha 001.cbz")+"/pages/0"); rec.Code != 200 {
		t.Errorf("page from the online folder: %d %s", rec.Code, rec.Body.String())
	}
	id := store.PathToID("Beta/Beta 001.cbz")
	for _, p := range []string{"/pages/0", "/pages/0/thumbnail", "/manifest", "/info"} {
		if rec := get(h, "/comics/"+id+p); rec.Code < 400 {
			t.Errorf("%s from the offline folder: %d, want an error", p, rec.Code)
		}
	}
}

func TestOfflineFolderDoesNotFailHealthz(t *testing.T) {
	_, h, _, b := serveOffline(t)
	os.RemoveAll(b)
	if rec := get(h, "/healthz"); rec.Code != 200 {
		t.Errorf("healthz = %d %s", rec.Code, rec.Body.String())
	}
}

func TestOfflineFolderInSources(t *testing.T) {
	srv, _, a, b := serveOffline(t)
	got := getSources(t, srv)
	if len(got) != 2 || got[0].Path != a || !got[0].Online || got[1].Path != b || got[1].Online || got[1].Writable || got[1].SeriesCount != 1 {
		t.Errorf("sources = %+v", got)
	}
}

func TestOfflineFolderNotBrowsed(t *testing.T) {
	_, h, _, _ := serveOffline(t)
	if body := get(h, "/browse").Body.String(); !strings.Contains(body, "Alpha") || strings.Contains(body, "Beta") {
		t.Errorf("browse = %s", body)
	}
}

// The KOReader index drops comics it can't find once any comic is found.
func TestOfflineFolderKeepsKosyncIndex(t *testing.T) {
	srv, _, _, _ := serveOffline(t)
	store.SetOfflineRoots(nil)
	ix := srv.kosyncIndexer()
	ix.reindex(srv, true)
	before, _ := srv.Store.ListKosyncDocuments()
	if len(before) != 4 {
		t.Fatalf("indexed %d comics, want 4", len(before))
	}
	store.SetOfflineRoots([]string{srv.ComicDirs[1]})
	ix.reindex(srv, true)
	if after, _ := srv.Store.ListKosyncDocuments(); len(after) != 4 {
		t.Errorf("index has %d comics, want 4", len(after))
	}
}

// These find the folder by name in any root: with b offline they would rename
// a's folder and move b's rows to it.
func TestOfflineFolderRefusesRenames(t *testing.T) {
	_, h, a, _ := serveOffline(t)
	addComics(t, a, "Beta/Beta 001.cbz")
	for _, r := range []*http.Request{
		httptest.NewRequest("PUT", "/series/beta/rename-folder", strings.NewReader(`{"name":"Renamed"}`)),
		httptest.NewRequest("POST", "/series/beta/apply-template", nil),
		httptest.NewRequest("PUT", "/comics/"+store.PathToID("Beta/Beta 001.cbz")+"/rename", strings.NewReader(`{"name":"Renamed"}`)),
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "offline") {
			t.Errorf("%s = %d %s", r.URL.Path, rec.Code, rec.Body.String())
		}
	}
	if _, err := os.Stat(filepath.Join(a, "Beta", "Beta 001.cbz")); err != nil {
		t.Errorf("the online folder's series was renamed: %v", err)
	}
}

// An offline folder's comics are no sign that the other folder is there.
func TestOfflineFolderDoesNotVouchForAnotherInKosyncIndex(t *testing.T) {
	srv, _, a, b := serveOffline(t)
	store.SetOfflineRoots(nil)
	ix := srv.kosyncIndexer()
	ix.reindex(srv, true)
	store.SetOfflineRoots([]string{b})
	os.RemoveAll(a) // unmounted, not declared
	ix.reindex(srv, true)
	if after, _ := srv.Store.ListKosyncDocuments(); len(after) != 4 {
		t.Errorf("index has %d comics, want 4", len(after))
	}
}
