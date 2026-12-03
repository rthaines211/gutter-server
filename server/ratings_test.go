package server

import (
	"bytes"
	"net/http/httptest"
	"testing"
)

func TestPutRating(t *testing.T) {
	srv := newTestServer(t)
	put := func(body string) int {
		req := httptest.NewRequest("PUT", "/ratings/c1", bytes.NewBufferString(body))
		req.SetPathValue("id", "c1")
		w := httptest.NewRecorder()
		srv.HandlePutRating(w, req)
		return w.Code
	}
	for _, c := range []struct {
		body string
		want int
	}{
		{`{"stars":4,"rated_at":1000}`, 204},
		{`{"stars":4,"rated_at":900}`, 409},
		{`{"stars":6,"rated_at":2000}`, 400},
		{`{"stars":-1,"rated_at":2000}`, 400},
		{`{"stars":3}`, 400},
		{`nope`, 400},
	} {
		if got := put(c.body); got != c.want {
			t.Errorf("%s: got %d, want %d", c.body, got, c.want)
		}
	}
}
