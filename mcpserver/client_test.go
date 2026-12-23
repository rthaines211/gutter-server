package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/rthaines211/gutter-server/server"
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

func TestQueues(t *testing.T) {
	answer := func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.RequestURI() != "/queues" {
			t.Errorf("request %s %s", r.Method, r.URL)
		}
		w.Write([]byte(`[{"id":"q1","name":"One","series_ids":["b","a"]},{"id":"q2","name":"Two","series_ids":[]}]`))
	}
	srv := httptest.NewServer(http.HandlerFunc(answer))
	defer srv.Close()
	qs, err := NewClient(srv.URL, pw).Queues(context.Background())
	if err != nil || len(qs) != 2 || qs[0].Name != "One" || !reflect.DeepEqual(qs[0].SeriesIDs, []string{"b", "a"}) || qs[1].ID != "q2" {
		t.Fatalf("queues %+v err %v", qs, err)
	}
	for msg, h := range map[string]http.HandlerFunc{
		msgNoQueues:  http.NotFound,
		msgNotComics: func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("<html>hi</html>")) },
	} {
		srv := httptest.NewServer(h)
		_, err := NewClient(srv.URL, pw).Queues(context.Background())
		wantMsg(t, err, msg, srv.URL)
		srv.Close()
	}
}

func TestPutQueue(t *testing.T) {
	var got *http.Request
	var sent map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r
		json.NewDecoder(r.Body).Decode(&sent)
	}))
	defer srv.Close()
	q := server.QueueResponse{ID: "q/1", Name: "One", Icon: "star", Color: "#112233", Position: 3, SeriesIDs: []string{"b", "a"}}
	if err := NewClient(srv.URL, pw).PutQueue(context.Background(), q); err != nil {
		t.Fatal(err)
	}
	if got.Method != "PUT" || got.URL.EscapedPath() != "/queues/q%2F1" || got.Header.Get("Content-Type") != "application/json" {
		t.Errorf("request %s %s %v", got.Method, got.URL.EscapedPath(), got.Header)
	}
	if u, p, ok := got.BasicAuth(); !ok || u != "lcs" || p != pw || got.Header.Get("X-Device-ID") != "claude-lcs" {
		t.Errorf("login %q %q %v, headers %v", u, p, ok, got.Header)
	}
	for k, want := range map[string]any{"name": "One", "icon": "star", "color": "#112233", "position": 3.0, "series_ids": []any{"b", "a"}} {
		if !reflect.DeepEqual(sent[k], want) {
			t.Errorf("%s: sent %v", k, sent[k])
		}
	}
}

func TestPutQueueFailures(t *testing.T) {
	var hit atomic.Bool
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hit.Store(true) }))
	defer other.Close()
	status := func(code int) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(code) }
	}
	for name, c := range map[string]struct {
		h   http.HandlerFunc
		msg string
	}{
		"401": {status(401), msgPassword},
		"400": {status(400), msgRefused},
		"302": {func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, other.URL, 302) }, msgRefused},
		"502": {status(502), msgUnsure},
		"cut": {func(w http.ResponseWriter, r *http.Request) { panic(http.ErrAbortHandler) }, msgUnsure},
	} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(c.h)
			defer srv.Close()
			err := NewClient(srv.URL, pw).PutQueue(context.Background(), server.QueueResponse{ID: "q", Name: "One"})
			wantMsg(t, err, c.msg, srv.URL)
		})
	}
	if hit.Load() {
		t.Error("redirect was followed")
	}
}
