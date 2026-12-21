package server

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/rthaines211/local-comic-server/store"
)

type searchSeries struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Publisher string `json:"publisher"`
	Year      int    `json:"year"`
	CoverURL  string `json:"cover_url"`
}

type searchIssue struct {
	store.IssueHit
	CoverURL string `json:"cover_url"`
}

// HandleSearch serves GET /search?q=&limit= for the app's command palette.
func (s *Server) HandleSearch(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	limit := 20
	if n, err := strconv.Atoi(r.URL.Query().Get("limit")); err == nil && n > 0 {
		limit = min(n, 100)
	}
	out := struct {
		Series []searchSeries `json:"series"`
		Issues []searchIssue  `json:"issues"`
	}{[]searchSeries{}, []searchIssue{}}
	if q != "" {
		all, err := s.Store.ListSeries()
		if err != nil {
			writeInternalError(w, err)
			return
		}
		for _, sr := range opdsFilterSeries(all, q) {
			if len(out.Series) == limit {
				break
			}
			out.Series = append(out.Series, searchSeries{sr.ID, sr.Name, sr.Publisher, sr.Year, "/library/" + sr.ID + "/cover"})
		}
		hits, err := s.Store.SearchIssues(q, limit)
		if err != nil {
			writeInternalError(w, err)
			return
		}
		for _, h := range hits {
			out.Issues = append(out.Issues, searchIssue{h, "/comics/" + h.ID + "/cover"})
		}
	}
	writeJSON(w, out)
}
