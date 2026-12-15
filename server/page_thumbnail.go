package server

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
)

// HandlePageThumbnail serves a 300px-wide JPEG of one page, cached on disk
// under CoverDir/page_thumbs/<hex(sha256(id))>/<num>.jpg. The id is hashed
// because base64 ids can exceed the 255-byte filename limit.
func (s *Server) HandlePageThumbnail(w http.ResponseWriter, r *http.Request) {
	s.notePageServed() // let the tagger worker yield while the user scrubs
	id := r.PathValue("id")
	num, err := strconv.Atoi(r.PathValue("num"))
	if err != nil || num < 0 {
		writeJSONError(w, http.StatusBadRequest, "invalid page number")
		return
	}
	root := s.CoverDir
	if root == "" {
		root = os.TempDir()
	}
	sum := sha256.Sum256([]byte(id))
	dir := filepath.Join(root, "page_thumbs", hex.EncodeToString(sum[:]))
	thumb := filepath.Join(dir, strconv.Itoa(num)+".jpg")

	absPath, resolveErr := s.resolveComicPath(id)
	if ts, err := os.Stat(thumb); err == nil {
		// A missing archive with a cached thumbnail serves the cache.
		fresh := resolveErr != nil
		if !fresh {
			if as, err := os.Stat(absPath); err == nil {
				fresh = !as.ModTime().After(ts.ModTime())
			}
		}
		if fresh {
			serveThumb(w, thumb)
			return
		}
	}
	if resolveErr != nil {
		writeJSONError(w, http.StatusNotFound, resolveErr.Error())
		return
	}

	cached, err := getArchive(absPath)
	if err != nil {
		writeInternalError(w, err)
		return
	}
	cached.mu.Lock()
	rc, _, err := cached.reader.PageAt(num)
	cached.mu.Unlock()
	if err != nil {
		writeJSONError(w, http.StatusNotFound, err.Error())
		return
	}
	defer rc.Close()

	if err := os.MkdirAll(dir, 0o755); err != nil {
		writeInternalError(w, err)
		return
	}
	tmp, err := os.CreateTemp(dir, strconv.Itoa(num)+".*.tmp")
	if err != nil {
		writeInternalError(w, err)
		return
	}
	tmp.Close()
	defer os.Remove(tmp.Name()) // no-op after a successful rename
	if err := GenerateThumbnail(rc, tmp.Name()); err != nil {
		writeJSONError(w, http.StatusUnprocessableEntity, "page is not a decodable image")
		return
	}
	if err := os.Rename(tmp.Name(), thumb); err != nil {
		writeInternalError(w, err)
		return
	}
	serveThumb(w, thumb)
}

func serveThumb(w http.ResponseWriter, path string) {
	f, err := os.Open(path)
	if err != nil {
		writeInternalError(w, err)
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "public, max-age=86400")
	io.Copy(w, f)
}
