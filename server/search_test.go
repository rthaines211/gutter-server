package server

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestSearchHandlerShape(t *testing.T) {
	srv := &Server{Store: newIntegrationTestStore(t), Password: "pw"}
	rec := seenReq(srv, "/search", "pw", nil)
	if rec.Code != 200 || strings.TrimSpace(rec.Body.String()) != `{"series":[],"issues":[]}` {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	var body map[string]json.RawMessage
	rec = seenReq(srv, "/search?q=zzzz&limit=5", "pw", nil)
	if json.Unmarshal(rec.Body.Bytes(), &body) != nil || string(body["series"]) != "[]" || string(body["issues"]) != "[]" {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if rec := seenReq(srv, "/search", "bad", nil); rec.Code != 401 {
		t.Fatalf("unauth %d", rec.Code)
	}
}
