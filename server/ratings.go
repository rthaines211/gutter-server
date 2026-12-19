package server

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/rthaines211/gutter-server/store"
)

type PutRatingRequest struct {
	Stars   int   `json:"stars"`
	RatedAt int64 `json:"rated_at"`
}

// HandlePutRating sets (1–5) or clears (0) a personal issue rating.
func (s *Server) HandlePutRating(w http.ResponseWriter, r *http.Request) {
	var req PutRatingRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if req.Stars < 0 || req.Stars > 5 {
		writeJSONError(w, http.StatusBadRequest, "stars must be 0-5")
		return
	}
	if req.RatedAt <= 0 {
		writeJSONError(w, http.StatusBadRequest, "rated_at required")
		return
	}
	if err := s.Store.UpsertRating(store.Rating{ComicID: r.PathValue("id"), Stars: req.Stars, RatedAt: req.RatedAt}); err != nil {
		if errors.Is(err, store.ErrStaleWrite) {
			writeJSONError(w, http.StatusConflict, "stale rating write")
			return
		}
		writeInternalError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
