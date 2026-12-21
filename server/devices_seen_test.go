package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/rthaines211/local-comic-server/store"
)

// seenServer runs the device write inline so tests need no waiting; writes
// counts how many times the middleware went to the DB.
func seenServer(t *testing.T) (srv *Server, writes *int) {
	t.Helper()
	n := 0
	srv = &Server{Store: newIntegrationTestStore(t), Password: "pw"}
	srv.deviceGo = func(f func()) { n++; f() }
	return srv, &n
}

func seenReq(srv *Server, path, pass string, hdr map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("GET", path, nil)
	req.SetBasicAuth("u", pass)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	srv.NewRouter().ServeHTTP(rec, req)
	return rec
}

func listSeen(t *testing.T, srv *Server) []store.SeenDevice {
	t.Helper()
	// The listing request is itself recorded, as "probe"; drop it.
	rec := seenReq(srv, "/devices/seen", "pw", map[string]string{"X-Device-ID": "probe"})
	var body struct{ Devices []store.SeenDevice }
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &body) != nil {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	var out []store.SeenDevice
	for _, d := range body.Devices {
		if d.ID != "probe" {
			out = append(out, d)
		}
	}
	return out
}

func TestRecordDeviceByHeader(t *testing.T) {
	srv, _ := seenServer(t)
	seenReq(srv, "/library", "pw", map[string]string{"X-Device-ID": "ipad-1", "X-Device-Name": "Ryan's iPad"})
	ds := listSeen(t, srv)
	if len(ds) != 1 || ds[0].ID != "ipad-1" || ds[0].Name != "Ryan's iPad" {
		t.Fatalf("got %+v", ds)
	}
}

func TestRecordDeviceFallbackUA(t *testing.T) {
	srv, _ := seenServer(t)
	hdr := map[string]string{"User-Agent": "KOReader/2024"}
	seenReq(srv, "/library", "pw", hdr)
	ds := listSeen(t, srv)
	if len(ds) != 1 || ds[0].Name != "KOReader/2024" || ds[0].ID == "" {
		t.Fatalf("got %+v", ds)
	}
}

func TestRecordDeviceUnauthenticatedIgnored(t *testing.T) {
	srv, writes := seenServer(t)
	if rec := seenReq(srv, "/library", "wrong", map[string]string{"X-Device-ID": "x"}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("code %d", rec.Code)
	}
	if *writes != 0 || len(listSeen(t, srv)) != 0 {
		t.Fatal("unauthenticated request recorded a device")
	}
}

func TestRecordDeviceThrottled(t *testing.T) {
	srv, writes := seenServer(t)
	for i := 0; i < 10; i++ {
		seenReq(srv, "/library", "pw", map[string]string{"X-Device-ID": "ipad-1"})
	}
	if *writes != 1 {
		t.Fatalf("writes = %d, want 1", *writes)
	}
}
