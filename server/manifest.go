package server

import (
	"encoding/json"
	"image"
	"net/http"
	"os"
	"strconv"
)

type manifestPage struct {
	Width  int `json:"width"`
	Height int `json:"height"`
}

// HandleComicManifest returns each page's pixel size, indexed like /pages/{num}.
func (s *Server) HandleComicManifest(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	absPath, err := s.resolveComicPath(id)
	if err != nil {
		writeJSONError(w, http.StatusNotFound, err.Error())
		return
	}
	st, err := os.Stat(absPath)
	if err != nil {
		writeJSONError(w, http.StatusNotFound, err.Error())
		return
	}
	key := "manifest:" + id + ":" + strconv.FormatInt(st.ModTime().UnixNano(), 10)
	pages, ok := s.Cache.Get(key)
	if !ok {
		cached, err := getArchive(absPath)
		if err != nil {
			writeInternalError(w, err)
			return
		}
		cached.mu.Lock()
		out := make([]manifestPage, cached.reader.PageCount())
		for i := range out {
			rc, _, err := cached.reader.PageAt(i)
			if err != nil {
				continue
			}
			if cfg, _, err := image.DecodeConfig(rc); err == nil {
				out[i] = manifestPage{cfg.Width, cfg.Height}
			}
			rc.Close()
		}
		cached.mu.Unlock()
		pages = out
		s.Cache.Set(key, pages)
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-cache")
	json.NewEncoder(w).Encode(map[string]any{"pages": pages})
}
