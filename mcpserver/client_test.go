package mcpserver

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

const pw = "s3cret-pw"

func wantMsg(t *testing.T, err error, msg, url string) {
	t.Helper()
	want := strings.ReplaceAll(msg, "{url}", url)
	var ue UserError
	if !errors.As(err, &ue) || string(ue) != want {
		t.Fatalf("got %v, want %q", err, want)
	}
	if strings.Contains(err.Error(), pw) {
		t.Fatalf("error holds the password: %v", err)
	}
}

func TestSyncSendsLoginAndDeviceName(t *testing.T) {
	var got *http.Request
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r
		w.Write([]byte(`{"server_time":5,"series":[],"progress":[]}`))
	}))
	defer srv.Close()
	resp, err := NewClient(srv.URL, pw).Sync(context.Background(), 0)
	if err != nil || resp.ServerTime != 5 {
		t.Fatalf("resp %+v err %v", resp, err)
	}
	if got.Method != "GET" || got.URL.Path != "/sync" || got.URL.RawQuery != "since=0" {
		t.Errorf("request %s %s", got.Method, got.URL)
	}
	if u, p, ok := got.BasicAuth(); !ok || u != "lcs" || p != pw {
		t.Errorf("auth %q %q %v", u, p, ok)
	}
	if got.Header.Get("X-Device-ID") != "claude-lcs" || got.Header.Get("X-Device-Name") != "Claude (LCS)" {
		t.Errorf("device headers %v", got.Header)
	}
}

func TestHistory(t *testing.T) {
	var path string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.RequestURI()
		w.Write([]byte(`{"sessions":[{"comic_id":"c1","pages_read":4}],"total":1,"page":1,"limit":200}`))
	}))
	defer srv.Close()
	h, err := NewClient(srv.URL, pw).History(context.Background())
	if err != nil || len(h) != 1 || h[0].ComicID != "c1" || path != "/stats/history?page=1&limit=200" {
		t.Fatalf("h %+v err %v path %s", h, err, path)
	}
}

func TestEachCallUsesItsOwnConnection(t *testing.T) {
	var conns atomic.Int32
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"server_time":5}`))
	}))
	srv.Config.ConnState = func(_ net.Conn, s http.ConnState) {
		if s == http.StateNew {
			conns.Add(1)
		}
	}
	srv.Start()
	defer srv.Close()
	c := NewClient(srv.URL, pw)
	for range 2 {
		if _, err := c.Sync(context.Background(), 0); err != nil {
			t.Fatal(err)
		}
	}
	if n := conns.Load(); n != 2 {
		t.Fatalf("%d connections for 2 calls", n)
	}
}

func TestWrongPassword(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "no", http.StatusUnauthorized)
	}))
	defer srv.Close()
	_, err := NewClient(srv.URL, pw).Sync(context.Background(), 0)
	wantMsg(t, err, msgPassword, srv.URL)
}

func TestUnreachable(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close()
	_, err := NewClient(url, pw).Sync(context.Background(), 0)
	wantMsg(t, err, msgUnreachable, url)
}

func TestServerErrorIsUnreachable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer srv.Close()
	_, err := NewClient(srv.URL, pw).Sync(context.Background(), 0)
	wantMsg(t, err, msgUnreachable, srv.URL)
}

func TestCutOffBodyIsAnError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "100")
		w.Write([]byte(`{"server_time":5`))
	}))
	defer srv.Close()
	_, err := NewClient(srv.URL, pw).Sync(context.Background(), 0)
	wantMsg(t, err, msgUnreachable, srv.URL)
}

func TestCancelledCallerGetsItsOwnError(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := NewClient(srv.URL, pw).Sync(ctx, 0)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
}

func TestNotAComicServer(t *testing.T) {
	for name, h := range map[string]http.HandlerFunc{
		"html":         func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("<html>hi</html>")) },
		"404":          http.NotFound,
		"no timestamp": func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(`{"series":[]}`)) },
	} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(h)
			defer srv.Close()
			_, err := NewClient(srv.URL, pw).Sync(context.Background(), 0)
			wantMsg(t, err, msgNotComics, srv.URL)
		})
	}
}

func TestRefusesRedirect(t *testing.T) {
	hit := false
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hit = true }))
	defer other.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL, http.StatusFound)
	}))
	defer srv.Close()
	_, err := NewClient(srv.URL, pw).Sync(context.Background(), 0)
	wantMsg(t, err, msgNotComics, srv.URL)
	if hit {
		t.Fatal("redirect was followed")
	}
}

func TestMessagesHideLoginInAddress(t *testing.T) {
	for _, addr := range []string{
		"http://me:hunter2@127.0.0.1:1", "http:me:hunter2@127.0.0.1:1", "http:/me:hunter2@127.0.0.1:1",
		"me:hunter2@127.0.0.1:1", "http://me:hunter2@127.0.0.1:1/%zz",
		"http://http://me:hunter2@127.0.0.1:1", "http://me:12/hunter2@127.0.0.1:1",
	} {
		_, err := NewClient(addr, pw).Sync(context.Background(), 0)
		if err == nil || strings.Contains(err.Error(), "hunter2") || !strings.Contains(err.Error(), "the saved address") {
			t.Fatalf("%s: %v", addr, err)
		}
	}
}
