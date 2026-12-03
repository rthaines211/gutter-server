package server

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSyncIncludesRatings(t *testing.T) {
	srv := newTestServer(t)
	sync := func() string {
		w := httptest.NewRecorder()
		srv.HandleSync(w, httptest.NewRequest("GET", "/sync?since=0", nil))
		return w.Body.String()
	}
	if body := sync(); !strings.Contains(body, `"ratings":[]`) {
		t.Fatalf("empty server: want ratings:[] in %s", body)
	}
	req := httptest.NewRequest("PUT", "/ratings/c1", bytes.NewBufferString(`{"stars":4,"rated_at":1000}`))
	req.SetPathValue("id", "c1")
	w := httptest.NewRecorder()
	srv.HandlePutRating(w, req)
	if w.Code != 204 {
		t.Fatalf("put: %d", w.Code)
	}
	var resp struct {
		Ratings []struct {
			ComicID string `json:"comic_id"`
			Stars   int    `json:"stars"`
		} `json:"ratings"`
	}
	if err := json.Unmarshal([]byte(sync()), &resp); err != nil {
		t.Fatal(err)
	}
	if len(resp.Ratings) != 1 || resp.Ratings[0].ComicID != "c1" || resp.Ratings[0].Stars != 4 {
		t.Fatalf("got %+v", resp.Ratings)
	}
}
