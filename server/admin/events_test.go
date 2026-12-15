package admin

import (
	"bufio"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestEventHubNeverBlocks(t *testing.T) {
	h := NewEventHub()
	_, cancel := h.Subscribe()
	defer cancel()
	done := make(chan struct{})
	go func() {
		for i := 0; i < 1000; i++ {
			h.Publish("x", i)
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Publish blocked on a full subscriber")
	}
}

func TestEventHubUnsubscribe(t *testing.T) {
	h := NewEventHub()
	_, cancel := h.Subscribe()
	if h.Subscribers() != 1 {
		t.Fatalf("subscribers = %d", h.Subscribers())
	}
	cancel()
	cancel() // idempotent
	if h.Subscribers() != 0 {
		t.Fatalf("subscribers = %d after cancel", h.Subscribers())
	}
	var nilHub *EventHub
	nilHub.Publish("x", nil)
}

func TestAPIEventsStream(t *testing.T) {
	e := newReviewEnv(t)
	e.a.Events = NewEventHub()
	srv := httptest.NewServer(e.mux)
	defer srv.Close()

	resp, err := http.Get(srv.URL + "/admin/events")
	if err != nil {
		t.Fatal(err)
	}
	br := bufio.NewReader(resp.Body)
	frame := func() string {
		var sb strings.Builder
		for {
			line, err := br.ReadString('\n')
			if err != nil {
				t.Fatalf("read: %v (got %q)", err, sb.String())
			}
			if line == "\n" {
				return sb.String()
			}
			sb.WriteString(line)
		}
	}
	if f := frame(); !strings.HasPrefix(f, "event: state\n") {
		t.Fatalf("first frame = %q", f)
	}
	e.a.Events.Publish("scan.started", map[string]int{"total": 3})
	if f := frame(); f != "event: scan.started\ndata: {\"total\":3}\n" {
		t.Fatalf("frame = %q", f)
	}
	resp.Body.Close()
	deadline := time.Now().Add(time.Second)
	for e.a.Events.Subscribers() != 0 {
		if time.Now().After(deadline) {
			t.Fatal("subscriber not released after client close")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestAPIJobs(t *testing.T) {
	e := newReviewEnv(t)
	e.a.matchRunning.Store(true)
	rec := httptest.NewRecorder()
	e.mux.ServeHTTP(rec, httptest.NewRequest("GET", "/admin/jobs", nil))
	body := rec.Body.String()
	if rec.Code != 200 || !strings.Contains(body, `"match_running":true`) || !strings.Contains(body, `"writeback_enabled":false`) {
		t.Fatalf("%d %s", rec.Code, body)
	}
}
