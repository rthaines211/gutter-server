package admin

import (
	"sync"
	"sync/atomic"
	"time"
)

type ScanLogEntry struct {
	Timestamp time.Time
	Level     string
	Message   string
}

type ScanResult struct {
	SeriesCount  int
	NewCount     int
	RemovedCount int
	WarningCount int
}

type ScanSnapshot struct {
	IsScanning      bool           `json:"is_scanning"`
	PipelineRunning bool           `json:"pipeline_running"`
	Scanned         int            `json:"scanned"`
	Total           int            `json:"total"`
	StartedAt       time.Time      `json:"started_at"`
	DurationMs      int64          `json:"duration_ms"`
	LastScanAt      time.Time      `json:"last_scan_at"`
	NewCount        int            `json:"new_count"`
	RemovedCount    int            `json:"removed_count"`
	WarningCount    int            `json:"warning_count"`
	LogEntries      []ScanLogEntry `json:"log_entries"`
}

type ScanState struct {
	mu               sync.RWMutex
	isScanning       bool
	scanned          int
	total            int
	scanStartedAt    time.Time
	lastScanAt       time.Time
	lastScanDuration time.Duration
	newCount         int
	removedCount     int
	warningCount     int
	logEntries       []ScanLogEntry

	// organizeRunning mirrors Admin.organizeRunning so the scanner (which has
	// no reference to Admin) can refuse to start while an organize apply is
	// mutating the same folders on disk. See canStartOrganize for the
	// reverse direction of this guard.
	organizeRunning atomic.Bool

	// pipelineRunning is true for the whole matching-pipeline run that
	// follows a scan, so clients keep polling past is_scanning=false.
	pipelineRunning atomic.Bool

	// Events receives scan progress events (set by main); nil publishes nothing.
	Events *EventHub

	lastProgress time.Time // guarded by mu; throttles scan.progress
}

// IsScanning reports whether a scan is currently in progress, without the
// cost of copying log entries the way Snapshot does.
func (ss *ScanState) IsScanning() bool {
	ss.mu.RLock()
	defer ss.mu.RUnlock()
	return ss.isScanning
}

// SetOrganizeRunning records whether an organize apply is in flight.
func (ss *ScanState) SetOrganizeRunning(running bool) {
	ss.organizeRunning.Store(running)
}

// IsOrganizeRunning reports whether an organize apply is in flight.
func (ss *ScanState) IsOrganizeRunning() bool {
	return ss.organizeRunning.Load()
}

// SetPipelineRunning records whether the matching pipeline is in flight.
func (ss *ScanState) SetPipelineRunning(running bool) {
	if ss.pipelineRunning.Swap(running) == running {
		return
	}
	typ := "pipeline.finished"
	if running {
		typ = "pipeline.started"
	}
	ss.Events.Publish(typ, map[string]any{})
}

// IsPipelineRunning reports whether the matching pipeline is in flight.
func (ss *ScanState) IsPipelineRunning() bool {
	return ss.pipelineRunning.Load()
}

func NewScanState() *ScanState {
	return &ScanState{}
}

func (ss *ScanState) StartScan() {
	ss.mu.Lock()
	ss.isScanning = true
	ss.scanStartedAt = time.Now()
	ss.scanned = 0
	ss.total = 0
	ss.logEntries = nil
	ss.lastProgress = time.Time{}
	ss.mu.Unlock()
	ss.Events.Publish("scan.started", map[string]any{})
}

func (ss *ScanState) SetTotal(n int) {
	ss.mu.Lock()
	ss.total = n
	scanned, total, ok := ss.progressLocked()
	ss.mu.Unlock()
	if ok {
		ss.Events.Publish("scan.progress", map[string]int{"scanned": scanned, "total": total})
	}
}

func (ss *ScanState) IncrScanned() {
	ss.mu.Lock()
	ss.scanned++
	scanned, total, ok := ss.progressLocked()
	ss.mu.Unlock()
	if ok {
		ss.Events.Publish("scan.progress", map[string]int{"scanned": scanned, "total": total})
	}
}

// progressLocked reports whether a scan.progress event is due: at most one per
// 250 ms, but always when the scan is complete. Caller holds ss.mu.
func (ss *ScanState) progressLocked() (scanned, total int, ok bool) {
	now := time.Now()
	if ss.scanned != ss.total && now.Sub(ss.lastProgress) < 250*time.Millisecond {
		return 0, 0, false
	}
	ss.lastProgress = now
	return ss.scanned, ss.total, true
}

func (ss *ScanState) AddLog(level, message string) {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	if len(ss.logEntries) < 100 {
		ss.logEntries = append(ss.logEntries, ScanLogEntry{
			Timestamp: time.Now(),
			Level:     level,
			Message:   message,
		})
	}
}

func (ss *ScanState) FinishScan(result ScanResult) {
	ss.mu.Lock()
	ss.isScanning = false
	ss.lastScanAt = time.Now()
	ss.lastScanDuration = time.Since(ss.scanStartedAt)
	ss.newCount = result.NewCount
	ss.removedCount = result.RemovedCount
	ss.warningCount = result.WarningCount
	dur := ss.lastScanDuration
	ss.mu.Unlock()
	ss.Events.Publish("scan.finished", map[string]int64{
		"new": int64(result.NewCount), "removed": int64(result.RemovedCount),
		"warnings": int64(result.WarningCount), "duration_ms": dur.Milliseconds(),
	})
}

func (ss *ScanState) Snapshot() ScanSnapshot {
	ss.mu.RLock()
	defer ss.mu.RUnlock()
	entries := make([]ScanLogEntry, len(ss.logEntries))
	copy(entries, ss.logEntries)
	return ScanSnapshot{
		IsScanning:      ss.isScanning,
		PipelineRunning: ss.pipelineRunning.Load(),
		Scanned:         ss.scanned,
		Total:           ss.total,
		StartedAt:       ss.scanStartedAt,
		DurationMs:      int64(ss.lastScanDuration / time.Millisecond),
		LastScanAt:      ss.lastScanAt,
		NewCount:        ss.newCount,
		RemovedCount:    ss.removedCount,
		WarningCount:    ss.warningCount,
		LogEntries:      entries,
	}
}
