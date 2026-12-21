package server

import (
	"archive/zip"
	"image/jpeg"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rthaines211/local-comic-server/cache"
)

// thumbSetup writes dir/rel as a CBZ of the given pages and returns a server, the comic id and the archive path.
func thumbSetup(t *testing.T, rel string, pages [][]byte) (*Server, string, string) {
	t.Helper()
	dir := t.TempDir()
	abs := filepath.Join(dir, rel)
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(abs)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for i, p := range pages {
		w, _ := zw.Create(string(rune('a'+i)) + ".png")
		w.Write(p)
	}
	zw.Close()
	f.Close()
	srv := &Server{ComicDirs: []string{dir}, CoverDir: t.TempDir(), Cache: cache.NewLRU(10)}
	return srv, pathToID(rel), abs
}

func getThumb(srv *Server, id, num string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("GET", "/comics/"+id+"/pages/"+num+"/thumbnail", nil)
	req.SetPathValue("id", id)
	req.SetPathValue("num", num)
	w := httptest.NewRecorder()
	srv.HandlePageThumbnail(w, req)
	return w
}

func TestPageThumbnail(t *testing.T) {
	srv, id, _ := thumbSetup(t, "m.cbz", [][]byte{pngBytes(t, 1200, 1800)})
	w := getThumb(srv, id, "0")
	if w.Code != 200 || w.Header().Get("Content-Type") != "image/jpeg" {
		t.Fatalf("code %d type %q", w.Code, w.Header().Get("Content-Type"))
	}
	cfg, err := jpeg.DecodeConfig(w.Body)
	if err != nil || cfg.Width != 300 || cfg.Height != 450 {
		t.Fatalf("cfg %+v err %v", cfg, err)
	}
	m, _ := filepath.Glob(filepath.Join(srv.CoverDir, "page_thumbs", "*", "0.jpg"))
	if len(m) != 1 {
		t.Fatalf("cache files %v", m)
	}
}

func TestPageThumbnailCached(t *testing.T) {
	srv, id, abs := thumbSetup(t, "m.cbz", [][]byte{pngBytes(t, 600, 900)})
	if w := getThumb(srv, id, "0"); w.Code != 200 {
		t.Fatalf("first: %d", w.Code)
	}
	os.Remove(abs)
	if w := getThumb(srv, id, "0"); w.Code != 200 {
		t.Fatalf("second: %d", w.Code)
	}
}

func TestPageThumbnailRegeneratesWhenArchiveNewer(t *testing.T) {
	srv, id, _ := thumbSetup(t, "m.cbz", [][]byte{pngBytes(t, 600, 900)})
	getThumb(srv, id, "0")
	m, _ := filepath.Glob(filepath.Join(srv.CoverDir, "page_thumbs", "*", "0.jpg"))
	os.WriteFile(m[0], []byte("stale"), 0o644)
	old := time.Now().Add(-time.Hour)
	os.Chtimes(m[0], old, old)
	if w := getThumb(srv, id, "0"); w.Code != 200 {
		t.Fatalf("code %d", w.Code)
	}
	if b, _ := os.ReadFile(m[0]); string(b) == "stale" {
		t.Fatal("stale thumbnail not regenerated")
	}
}

func TestPageThumbnailLongID(t *testing.T) {
	// A path component caps at 255 bytes, so nest folders to get a long id.
	rel := filepath.Join(strings.Repeat("s", 100), strings.Repeat("t", 100), strings.Repeat("u", 100), "m.cbz")
	srv, id, _ := thumbSetup(t, rel, [][]byte{pngBytes(t, 600, 900)})
	if len(id) <= 255 {
		t.Fatalf("id only %d bytes", len(id))
	}
	if w := getThumb(srv, id, "0"); w.Code != 200 {
		t.Fatalf("code %d: %s", w.Code, w.Body.String())
	}
}

func TestPageThumbnailBadPage(t *testing.T) {
	srv, id, _ := thumbSetup(t, "m.cbz", [][]byte{[]byte("junk")})
	w := getThumb(srv, id, "0")
	if w.Code != 422 || !strings.Contains(w.Body.String(), "page is not a decodable image") {
		t.Fatalf("code %d: %s", w.Code, w.Body.String())
	}
	if m, _ := filepath.Glob(filepath.Join(srv.CoverDir, "page_thumbs", "*", "*")); len(m) != 0 {
		t.Fatalf("leftover files %v", m)
	}
}

func TestPageThumbnailOutOfRange(t *testing.T) {
	srv, id, _ := thumbSetup(t, "m.cbz", [][]byte{pngBytes(t, 10, 10)})
	if w := getThumb(srv, id, "5"); w.Code != 404 {
		t.Fatalf("page: %d", w.Code)
	}
	if w := getThumb(srv, pathToID("nope.cbz"), "0"); w.Code != 404 {
		t.Fatalf("comic: %d", w.Code)
	}
}
