package admin

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rthaines211/local-comic-server/config"
	"github.com/rthaines211/local-comic-server/store"
)

func TestLineRingSplitsAndCaps(t *testing.T) {
	r := NewLineRing(1000)
	r.Write([]byte("a\nb"))
	r.Write([]byte("c\n"))
	got := r.Recent(10)
	if len(got) != 2 || got[0].Message != "a" || got[1].Message != "bc" {
		t.Fatalf("got %+v", got)
	}

	r = NewLineRing(1000)
	for i := 1; i <= 1005; i++ {
		fmt.Fprintf(r, "line %d\n", i)
	}
	got = r.Recent(5000)
	if len(got) != 1000 || got[0].Message != "line 6" || got[999].Message != "line 1005" {
		t.Fatalf("len %d first %q", len(got), got[0].Message)
	}
}

func getJSON(t *testing.T, e *reviewEnv, url string, v any) {
	t.Helper()
	rec := httptest.NewRecorder()
	e.mux.ServeHTTP(rec, httptest.NewRequest("GET", url, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("%s: %d %s", url, rec.Code, rec.Body)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), v); err != nil {
		t.Fatal(err)
	}
}

func TestAPILogsShape(t *testing.T) {
	e := newReviewEnv(t)
	e.a.ServerLog = NewLineRing(1000)
	e.a.RequestLog = NewRequestLog(10)
	e.a.ServerLog.Write([]byte("one\ntwo\n"))
	e.a.RequestLog.Add(LogEntry{Timestamp: time.Now(), Method: "GET", Path: "/x", StatusCode: 404, Duration: 1500 * time.Millisecond})
	var out struct {
		Server   []map[string]any `json:"server"`
		Requests []map[string]any `json:"requests"`
	}
	getJSON(t, e, "/admin/logs", &out)
	if len(out.Server) != 2 || out.Server[0]["message"] != "one" {
		t.Fatalf("server %+v", out.Server)
	}
	if len(out.Requests) != 1 || out.Requests[0]["status"] != float64(404) || out.Requests[0]["duration_ms"] != float64(1500) || out.Requests[0]["method"] != "GET" {
		t.Fatalf("requests %+v", out.Requests)
	}
}

func TestLineRingRedactsSecrets(t *testing.T) {
	r := NewLineRing(10)
	r.Write([]byte("Get \"https://x/api/?api_key=abc123&x=1\": boom password=hunter2\n"))
	got := r.Recent(1)[0].Message
	if strings.Contains(got, "abc123") || strings.Contains(got, "hunter2") {
		t.Fatalf("secret leaked: %s", got)
	}
	if !strings.Contains(got, "api_key=REDACTED&x=1") || !strings.Contains(got, "password=REDACTED") {
		t.Fatalf("rest of line lost: %s", got)
	}
}

func TestAPILogsRequestsOldestFirst(t *testing.T) {
	e := newReviewEnv(t)
	e.a.RequestLog = NewRequestLog(10)
	e.a.RequestLog.Add(LogEntry{Timestamp: time.Now(), Method: "GET", Path: "/first", StatusCode: 200})
	e.a.RequestLog.Add(LogEntry{Timestamp: time.Now(), Method: "GET", Path: "/second", StatusCode: 200})
	var out struct {
		Requests []map[string]any `json:"requests"`
	}
	getJSON(t, e, "/admin/logs", &out)
	if len(out.Requests) != 2 || out.Requests[0]["path"] != "/first" || out.Requests[1]["path"] != "/second" {
		t.Fatalf("order %+v", out.Requests)
	}
}

func TestAPIDirsAddCleansPath(t *testing.T) {
	e := newReviewEnv(t)
	cfg, err := config.Load(filepath.Join(t.TempDir(), "c.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	e.a.Config = cfg
	d := t.TempDir()
	if w := e.do("POST", "/admin/dirs", `{"dir":"`+d+`"}`); w.Code != 200 {
		t.Fatalf("first add %d %s", w.Code, w.Body)
	}
	if w := e.do("POST", "/admin/dirs", `{"dir":"`+d+`/"}`); w.Code != 400 {
		t.Fatalf("trailing slash should dup, got %d %s", w.Code, w.Body)
	}
}

func TestAPILogsLimitClamped(t *testing.T) {
	e := newReviewEnv(t)
	e.a.ServerLog = NewLineRing(2000)
	e.a.RequestLog = NewRequestLog(10)
	for i := 0; i < 1500; i++ {
		fmt.Fprintf(e.a.ServerLog, "l%d\n", i)
	}
	var out struct {
		Server []map[string]any `json:"server"`
	}
	getJSON(t, e, "/admin/logs?limit=99999", &out)
	if len(out.Server) != 1000 {
		t.Fatalf("got %d", len(out.Server))
	}
}

func TestAPIActivity(t *testing.T) {
	e := newReviewEnv(t)
	if err := e.st.InsertPipelineRun(store.PipelineRun{StartedAt: 1700000000000, FinishedAt: 1700000005000, SeriesCount: 1,
		Events: []store.PipelineEvent{{SeriesID: "s", SeriesName: "S", Kind: "flagged", Detail: "d"}}}); err != nil {
		t.Fatal(err)
	}
	var out struct {
		Runs []struct {
			StartedAt   string `json:"started_at"`
			SeriesCount int    `json:"series_count"`
			Attention   bool   `json:"attention"`
			Events      []struct {
				SeriesID string `json:"series_id"`
				Kind     string `json:"kind"`
			} `json:"events"`
		} `json:"runs"`
	}
	getJSON(t, e, "/admin/activity", &out)
	if len(out.Runs) != 1 || !out.Runs[0].Attention || len(out.Runs[0].Events) != 1 || out.Runs[0].Events[0].Kind != "flagged" {
		t.Fatalf("%+v", out)
	}
	if _, err := time.Parse(time.RFC3339, out.Runs[0].StartedAt); err != nil {
		t.Fatal(err)
	}
}
