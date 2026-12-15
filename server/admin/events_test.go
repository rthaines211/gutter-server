package admin

import (
	"bufio"
	"context"
	"errors"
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

// drainTypes returns the events currently buffered on ch.
func drainTypes(ch chan Event) (types []string, evs []Event) {
	for {
		select {
		case e := <-ch:
			types = append(types, e.Type)
			evs = append(evs, e)
		default:
			return
		}
	}
}

func TestScanEvents(t *testing.T) {
	hub := NewEventHub()
	ch, cancel := hub.Subscribe()
	defer cancel()
	ss := NewScanState()
	ss.Events = hub
	ss.StartScan()
	ss.SetTotal(3)
	for i := 0; i < 3; i++ {
		ss.IncrScanned()
	}
	ss.FinishScan(ScanResult{NewCount: 2})
	types, evs := drainTypes(ch)
	if len(types) < 3 || types[0] != "scan.started" || types[len(types)-1] != "scan.finished" || types[len(types)-2] != "scan.progress" {
		t.Fatalf("types = %v", types)
	}
	last := evs[len(evs)-2].Data.(map[string]int)
	if last["scanned"] != 3 || last["total"] != 3 {
		t.Fatalf("last progress = %v", last)
	}
	if fin := evs[len(evs)-1].Data.(map[string]int64); fin["new"] != 2 {
		t.Fatalf("finished = %v", fin)
	}
}

func TestScanProgressThrottled(t *testing.T) {
	hub := NewEventHub()
	ch, cancel := hub.Subscribe()
	defer cancel()
	ss := NewScanState()
	ss.Events = hub
	ss.SetTotal(10000)
	for i := 0; i < 10000; i++ {
		ss.IncrScanned()
	}
	types, _ := drainTypes(ch)
	if len(types) >= 50 {
		t.Fatalf("%d progress events, want < 50", len(types))
	}
}

func TestPipelineEventsOnChangeOnly(t *testing.T) {
	hub := NewEventHub()
	ch, cancel := hub.Subscribe()
	defer cancel()
	ss := NewScanState()
	ss.Events = hub
	ss.SetPipelineRunning(true)
	ss.SetPipelineRunning(true)
	ss.SetPipelineRunning(false)
	ss.SetPipelineRunning(false)
	types, _ := drainTypes(ch)
	if len(types) != 2 || types[0] != "pipeline.started" || types[1] != "pipeline.finished" {
		t.Fatalf("types = %v", types)
	}
}

func TestMatchEvents(t *testing.T) {
	e := newReviewEnv(t)
	e.a.Events = NewEventHub()
	ch, cancel := e.a.Events.Subscribe()
	defer cancel()
	release := make(chan struct{})
	e.a.runMatch = func(context.Context) error { <-release; return nil }
	if !e.a.startMatchRun() {
		t.Fatal("startMatchRun refused")
	}
	if ev := <-ch; ev.Type != "match.started" {
		t.Fatalf("first = %s", ev.Type)
	}
	close(release)
	select {
	case ev := <-ch:
		if ev.Type != "match.finished" {
			t.Fatalf("second = %s", ev.Type)
		}
		// A client reacting to match.finished must find the gate free.
		if e.a.matchRunning.Load() {
			t.Fatal("match gate still held when match.finished was published")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no match.finished")
	}
}

func TestWritebackResultEvents(t *testing.T) {
	hub := NewEventHub()
	a := &Admin{Events: hub}
	ch, cancel := hub.Subscribe()
	defer cancel()
	a.writebackResult("c1", nil)
	a.writebackResult("c2", errors.New("boom"))
	types, evs := drainTypes(ch)
	if len(types) != 2 || types[0] != "writeback.done" || types[1] != "writeback.error" {
		t.Fatalf("types = %v", types)
	}
	if m := evs[1].Data.(map[string]string); m["comic_id"] != "c2" || m["error"] != "boom" {
		t.Fatalf("data = %v", m)
	}
}
