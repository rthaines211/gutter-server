package admin

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/rthaines211/local-comic-server/config"
	"github.com/rthaines211/local-comic-server/store"
)

type fakeWB struct{ starts, stops int }

func (f *fakeWB) Start() { f.starts++ }
func (f *fakeWB) Stop()  { f.stops++ }

// wbEnv wires a real config file and a counting fake worker into a review env.
func wbEnv(t *testing.T) (*reviewEnv, *fakeWB, string) {
	t.Helper()
	e := newReviewEnv(t)
	path := filepath.Join(t.TempDir(), "config.yaml")
	yaml := "port: 9090\ncomic_dirs:\n  - " + e.a.ComicDirs[0] + "\n"
	if err := os.WriteFile(path, []byte(yaml), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	e.a.Config = cfg
	f := &fakeWB{}
	e.a.NewWritebackWorker = func() WritebackRunner { return f }
	return e, f, path
}

func TestAPIWritebackToggle(t *testing.T) {
	t.Setenv("GUTTER_WRITEBACK", "") // an inherited value would lock the toggle
	e, f, _ := wbEnv(t)
	if w := e.do("PUT", "/admin/writeback", `{"enabled":true}`); w.Code != 200 {
		t.Fatalf("status = %d: %s", w.Code, w.Body)
	}
	m := decodeMap(t, e.do("GET", "/admin/writeback", "").Body.Bytes())
	if m["enabled"] != true || m["writable"] != true || m["env_locked"] != false {
		t.Fatalf("body = %v", m)
	}
	if _, ok := m["counts"].(map[string]any)["pending"]; !ok {
		t.Fatalf("counts = %v", m["counts"])
	}
	e.do("PUT", "/admin/writeback", `{"enabled":true}`)
	if f.starts != 1 {
		t.Fatalf("starts = %d, want 1", f.starts)
	}
	if w := e.do("PUT", "/admin/writeback", `{"enabled":false}`); w.Code != 200 {
		t.Fatalf("status = %d: %s", w.Code, w.Body)
	}
	if f.stops != 1 {
		t.Fatalf("stops = %d, want 1", f.stops)
	}
	if m := decodeMap(t, e.do("GET", "/admin/writeback", "").Body.Bytes()); m["enabled"] != false {
		t.Fatalf("body = %v", m)
	}
}

func TestAPIWritebackReadOnly(t *testing.T) {
	t.Setenv("GUTTER_WRITEBACK", "")
	e, f, path := wbEnv(t)
	dir := e.a.ComicDirs[0]
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o755) })
	if !isReadOnly(dir) {
		t.Skip("directory stays writable (running as root?)")
	}
	before, _ := os.ReadFile(path)
	if w := e.do("PUT", "/admin/writeback", `{"enabled":true}`); w.Code != http.StatusConflict {
		t.Fatalf("status = %d: %s", w.Code, w.Body)
	}
	after, _ := os.ReadFile(path)
	if f.starts != 0 || string(before) != string(after) {
		t.Fatalf("starts = %d, config changed = %v", f.starts, string(before) != string(after))
	}
}

func isReadOnly(dir string) bool {
	f, err := os.CreateTemp(dir, "x")
	if err != nil {
		return true
	}
	f.Close()
	os.Remove(f.Name())
	return false
}

func TestAPIWritebackEnvLocked(t *testing.T) {
	t.Setenv("GUTTER_WRITEBACK", "false")
	e, f, path := wbEnv(t)
	before, _ := os.ReadFile(path)
	for _, body := range []string{`{"enabled":true}`, `{"enabled":false}`} {
		if w := e.do("PUT", "/admin/writeback", body); w.Code != http.StatusConflict {
			t.Fatalf("%s: status = %d: %s", body, w.Code, w.Body)
		}
	}
	after, _ := os.ReadFile(path)
	if f.starts != 0 || f.stops != 0 || string(before) != string(after) {
		t.Fatalf("starts=%d stops=%d changed=%v", f.starts, f.stops, string(before) != string(after))
	}
	if m := decodeMap(t, e.do("GET", "/admin/writeback", "").Body.Bytes()); m["env_locked"] != true {
		t.Fatalf("body = %v", m)
	}
}

func TestAPIWritebackEnqueue(t *testing.T) {
	e := newReviewEnv(t)
	sid := "saga"
	if err := e.st.UpsertSeries(store.Series{ID: sid, Name: "Saga", FolderPath: t.TempDir(), IssueCount: 2}); err != nil {
		t.Fatal(err)
	}
	if err := e.st.ReplaceIssues(sid, []store.Issue{
		{ID: "saga-1", SeriesID: sid, Filename: "Saga 001.cbz", Number: "1"},
		{ID: "saga-2", SeriesID: sid, Filename: "Saga 002.cbz", Number: "2"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := e.st.UpsertSeriesMatch(store.SeriesMatch{SeriesID: sid, Source: store.SourceComicVine, VolumeID: "49019", State: store.MatchStateConfirmed, UpdatedAt: 1}); err != nil {
		t.Fatal(err)
	}
	w := e.do("POST", "/admin/writeback/enqueue", "")
	if w.Code != 200 {
		t.Fatalf("status = %d: %s", w.Code, w.Body)
	}
	if m := decodeMap(t, w.Body.Bytes()); m["enqueued"] != float64(2) {
		t.Fatalf("body = %v", m)
	}
}
