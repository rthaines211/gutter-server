package admin

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"
)

// Event is one frame on the /admin/events stream.
type Event struct {
	Type string
	Data any
}

// EventHub fans events out to SSE subscribers.
type EventHub struct {
	mu   sync.Mutex
	subs map[chan Event]struct{}
}

func NewEventHub() *EventHub {
	return &EventHub{subs: map[chan Event]struct{}{}}
}

// Publish never blocks and is safe on a nil hub.
func (h *EventHub) Publish(typ string, data any) {
	if h == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for ch := range h.subs {
		select {
		case ch <- Event{typ, data}:
		default:
			// ponytail: drop on full buffer; clients resync from the state event on reconnect
		}
	}
}

// Subscribe returns a buffered channel and an idempotent cancel func.
func (h *EventHub) Subscribe() (chan Event, func()) {
	ch := make(chan Event, 64)
	h.mu.Lock()
	h.subs[ch] = struct{}{}
	h.mu.Unlock()
	return ch, func() {
		h.mu.Lock()
		delete(h.subs, ch)
		h.mu.Unlock()
	}
}

func (h *EventHub) Subscribers() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.subs)
}

// JobsSnapshot is the state of every background job, for GET /admin/jobs and
// the first frame of /admin/events.
type JobsSnapshot struct {
	Scan             ScanSnapshot `json:"scan"`
	MatchRunning     bool         `json:"match_running"`
	OrganizeRunning  bool         `json:"organize_running"`
	WritebackRunning bool         `json:"writeback_running"`
	WritebackEnabled bool         `json:"writeback_enabled"`
}

func (a *Admin) jobs() JobsSnapshot {
	var j JobsSnapshot
	if a.ScanState != nil {
		j.Scan = a.ScanState.Snapshot()
	}
	j.Scan.LogEntries = nil
	j.MatchRunning = a.matchRunning.Load()
	j.OrganizeRunning = a.organizeRunning.Load()
	j.WritebackRunning = a.writebackRunning.Load()
	a.wbMu.Lock()
	j.WritebackEnabled = a.wbWorker != nil
	a.wbMu.Unlock()
	return j
}

func (a *Admin) apiJobs(w http.ResponseWriter, r *http.Request) {
	apiJSON(w, a.jobs())
}

// eventsKeepalive is a var so tests can shorten it.
var eventsKeepalive = 25 * time.Second

func (a *Admin) apiEvents(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		apiError(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}
	ch, cancel := a.Events.Subscribe()
	defer cancel()

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	// The server-wide WriteTimeout would cut this stream off; ignored error:
	// only writers without a real connection (tests) fail here.
	rc := http.NewResponseController(w)
	// Each write re-arms a short deadline so a vanished peer can't pin this goroutine.
	arm := func() { _ = rc.SetWriteDeadline(time.Now().Add(eventsKeepalive + 10*time.Second)) }
	arm()
	w.WriteHeader(http.StatusOK)

	send := func(typ string, data any) bool {
		b, err := json.Marshal(data)
		if err != nil {
			return true // skip an unencodable event, keep the stream
		}
		arm()
		if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", typ, b); err != nil {
			return false
		}
		flusher.Flush()
		return true
	}
	if !send("state", a.jobs()) {
		return
	}
	tick := time.NewTicker(eventsKeepalive)
	defer tick.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case ev := <-ch:
			if !send(ev.Type, ev.Data) {
				return
			}
		case <-tick.C:
			arm()
			if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}
