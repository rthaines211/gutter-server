package mcpserver

import (
	"context"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/rthaines211/gutter-server/server"
)

// Snapshot is the library as of one sync. It is never changed afterwards.
type Snapshot struct {
	Series         []server.SyncSeriesResponse
	Progress       map[string]server.ReadingProgressResponse
	Sessions       []server.SessionHistoryEntry
	HistoryMissing bool
}

// State is finished, in_progress or unread. It reads the progress list only,
// never an issue's status.
func (s *Snapshot) State(issueID string) string {
	p, ok := s.Progress[issueID]
	switch {
	case !ok:
		return "unread"
	case p.CurrentPage >= p.TotalPages:
		return "finished"
	}
	return "in_progress"
}

// index is where a series stands in the list, or -1.
func (s *Snapshot) index(seriesID string) int {
	return slices.IndexFunc(s.Series, func(v server.SyncSeriesResponse) bool { return v.ID == seriesID })
}

// Library keeps a copy of the reading server's library and brings it up to
// date, one sync at a time, whenever a caller asks.
type Library struct {
	c           *Client
	wait        time.Duration
	historyWait time.Duration

	mu   sync.Mutex
	base context.Context // the process's context: syncs run on it, not on a caller's
	cur  *flight         // the sync running now, if any

	// Only the running sync touches these (see run). Maps are replaced, never
	// edited, so a Snapshot that holds one stays as it was.
	since    int64
	series   map[string]server.SyncSeriesResponse
	progress map[string]server.ReadingProgressResponse
}

type flight struct {
	done chan struct{}
	snap *Snapshot
	err  error
}

func NewLibrary(c *Client) *Library {
	return &Library{c: c, wait: 45 * time.Second, historyWait: 10 * time.Second, base: context.Background()}
}

// Start begins the first sync in the background, on ctx.
func (l *Library) Start(ctx context.Context) {
	l.mu.Lock()
	l.base = ctx
	l.begin()
	l.mu.Unlock()
}

// begin returns the running sync, starting one if none is. l.mu is held.
func (l *Library) begin() *flight {
	if l.cur == nil {
		f := &flight{done: make(chan struct{})}
		l.cur = f
		go l.run(f, l.base)
	}
	return l.cur
}

// Snapshot waits for a sync that is running or starts one, for at most l.wait
// in all. A caller that gives up leaves the sync going.
func (l *Library) Snapshot(ctx context.Context) (*Snapshot, error) {
	l.mu.Lock()
	f := l.begin()
	l.mu.Unlock()
	t := time.NewTimer(l.wait)
	defer t.Stop()
	select {
	case <-f.done:
		return f.snap, f.err
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-t.C:
		return nil, UserError(msgLoading)
	}
}

func (l *Library) run(f *flight, ctx context.Context) {
	f.snap, f.err = l.fetch(ctx)
	l.mu.Lock()
	l.cur = nil
	l.mu.Unlock()
	close(f.done)
}

func (l *Library) fetch(ctx context.Context) (*Snapshot, error) {
	resp, err := l.c.Sync(ctx, l.since)
	if err != nil {
		return nil, err // the data and `since` stay as they were
	}
	// ponytail: copies every series per sync; fine for a home library.
	// A change whose id isn't listed was deleted while the server built its answer.
	seriesIDs := make(map[string]bool, len(resp.SeriesIDs))
	series := make(map[string]server.SyncSeriesResponse, len(resp.SeriesIDs))
	for _, id := range resp.SeriesIDs {
		seriesIDs[id] = true
		if v, ok := l.series[id]; ok {
			series[id] = v
		}
	}
	for _, v := range resp.Series {
		if seriesIDs[v.ID] {
			series[v.ID] = v
		}
	}
	progressIDs := make(map[string]bool, len(resp.ProgressIDs))
	progress := make(map[string]server.ReadingProgressResponse, len(resp.ProgressIDs))
	for _, id := range resp.ProgressIDs {
		progressIDs[id] = true
		if v, ok := l.progress[id]; ok {
			progress[id] = v
		}
	}
	for _, v := range resp.Progress {
		if progressIDs[v.ComicID] {
			progress[v.ComicID] = v
		}
	}
	if l.since > 0 && (resp.ServerTime < l.since || len(series) < len(seriesIDs) || len(progress) < len(progressIDs)) {
		// The server's data went back (a restored backup), so what we hold can't
		// be trusted: start again from nothing, once, as since is now 0.
		l.since, l.series, l.progress = 0, nil, nil
		return l.fetch(ctx)
	}
	l.since, l.series, l.progress = resp.ServerTime, series, progress

	s := &Snapshot{Progress: progress, Series: make([]server.SyncSeriesResponse, 0, len(series))}
	for _, v := range series {
		s.Series = append(s.Series, v)
	}
	sort.Slice(s.Series, func(i, j int) bool {
		a, b := s.Series[i], s.Series[j]
		if x, y := strings.ToLower(a.Name), strings.ToLower(b.Name); x != y {
			return x < y
		}
		return a.ID < b.ID
	})
	hctx, cancel := context.WithTimeout(ctx, l.historyWait)
	defer cancel()
	if s.Sessions, err = l.c.History(hctx); err != nil {
		s.Sessions, s.HistoryMissing = nil, true
	}
	return s, nil
}
