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

// HandleSources reports each configured library folder, in registered-root order (ComicDirs if none registered),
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
	// The roots the scanner uses (admin add/remove-dir applies on restart).
	dirs := store.LibraryRoots()
	if len(dirs) == 0 {
		dirs = s.ComicDirs
	}
	out := make([]sourceInfo, 0, len(dirs))
	for _, dir := range dirs {
		online := false
		if !store.RootOffline(dir) {
			_, err := os.ReadDir(dir)
			online = err == nil
		}
		out = append(out, sourceInfo{dir, online, online && writeback.Writable([]string{dir}), counts[dir]})
	}
	writeJSON(w, out)
}
