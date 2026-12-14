package server

import (
	"net/http"
	"os"

	"github.com/rthaines211/gutter-server/store"
	"github.com/rthaines211/gutter-server/writeback"
)

type sourceInfo struct {
	Path        string `json:"path"`
	Online      bool   `json:"online"`
	Writable    bool   `json:"writable"`
	SeriesCount int    `json:"series_count"`
}

// HandleSources reports each configured library folder, in ComicDirs order,
// with its online/writable state and series count.
func (s *Server) HandleSources(w http.ResponseWriter, r *http.Request) {
	counts := map[string]int{}
	if s.Store != nil {
		all, err := s.Store.ListSeries()
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}
		for _, se := range all {
			if root, ok := store.RootOf(se.FolderPath); ok {
				counts[root]++
			}
		}
	}
	out := make([]sourceInfo, 0, len(s.ComicDirs))
	for _, dir := range s.ComicDirs {
		_, err := os.ReadDir(dir)
		online := err == nil
		out = append(out, sourceInfo{dir, online, online && writeback.Writable([]string{dir}), counts[dir]})
	}
	writeJSON(w, out)
}
