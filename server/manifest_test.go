package server

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/png"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/rthaines211/local-comic-server/cache"
)

func pngBytes(t *testing.T, w, h int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewGray(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

type pageSize struct{ Width, Height int }

// getManifest writes a CBZ of the named pages and fetches its manifest.
func getManifest(t *testing.T, names []string, pages [][]byte) []pageSize {
	t.Helper()
	dir := t.TempDir()
	f, err := os.Create(filepath.Join(dir, "m.cbz"))
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for i, n := range names {
		w, _ := zw.Create(n)
		w.Write(pages[i])
	}
	zw.Close()
	f.Close()
	srv := &Server{ComicDirs: []string{dir}, Cache: cache.NewLRU(10)}
	id := pathToID("m.cbz")
	req := httptest.NewRequest("GET", "/comics/"+id+"/manifest", nil)
	req.SetPathValue("id", id)
	w := httptest.NewRecorder()
	srv.HandleComicManifest(w, req)
	if w.Code != 200 {
		t.Fatalf("code %d: %s", w.Code, w.Body.String())
	}
	var out struct{ Pages []pageSize }
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out.Pages
}

func TestManifestSizes(t *testing.T) {
	got := getManifest(t, []string{"01.png", "02.png"},
		[][]byte{pngBytes(t, 800, 1200), pngBytes(t, 1600, 1200)})
	if len(got) != 2 || got[0] != (pageSize{800, 1200}) || got[1] != (pageSize{1600, 1200}) {
		t.Fatalf("got %+v", got)
	}
}

func TestManifestBadPage(t *testing.T) {
	got := getManifest(t, []string{"01.png", "02.jpg", "03.png"},
		[][]byte{pngBytes(t, 10, 20), []byte("junk"), pngBytes(t, 30, 40)})
	if len(got) != 3 || got[0] != (pageSize{10, 20}) || got[1] != (pageSize{0, 0}) || got[2] != (pageSize{30, 40}) {
		t.Fatalf("got %+v", got)
	}
}

func TestManifestWebP(t *testing.T) {
	// Known-valid 1x1 lossless WebP (no encoder available).
	b, _ := base64.StdEncoding.DecodeString("UklGRhoAAABXRUJQVlA4TA0AAAAvAAAAEAcQERGIiP4HAA==")
	got := getManifest(t, []string{"01.webp"}, [][]byte{b})
	if len(got) != 1 || got[0] != (pageSize{1, 1}) {
		t.Fatalf("got %+v", got)
	}
}

func TestManifestUnknownComic(t *testing.T) {
	srv := &Server{ComicDirs: []string{t.TempDir()}, Cache: cache.NewLRU(10)}
	id := pathToID("nope.cbz")
	req := httptest.NewRequest("GET", "/comics/"+id+"/manifest", nil)
	req.SetPathValue("id", id)
	w := httptest.NewRecorder()
	srv.HandleComicManifest(w, req)
	if w.Code != 404 {
		t.Fatalf("code %d", w.Code)
	}
}
