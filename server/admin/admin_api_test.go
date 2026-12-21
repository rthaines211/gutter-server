package admin

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/rthaines211/local-comic-server/store"
)

func decodeMap(t *testing.T, body []byte) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(body, &m); err != nil {
		t.Fatalf("bad json %q: %v", body, err)
	}
	return m
}

func TestAPIMatchRunBusyWhenOrganizing(t *testing.T) {
	e := newReviewEnv(t)
	called := false
	e.a.runMatch = func(context.Context) error { called = true; return nil }
	e.a.organizeRunning.Store(true)

	w := e.do("POST", "/admin/match/run", "")
	if w.Code != http.StatusConflict {
		t.Fatalf("status = %d: %s", w.Code, w.Body)
	}
	m := decodeMap(t, w.Body.Bytes())
	if m["error"] != "busy" || m["reason"] != "an organize apply is already running" {
		t.Fatalf("body = %v", m)
	}
	if called {
		t.Fatal("runMatch was called while organize held the gate")
	}
}

func TestAPIOrganizeApplyRequiresSeries(t *testing.T) {
	e := newReviewEnv(t)
	w := e.do("POST", "/admin/organize/apply", "")
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d: %s", w.Code, w.Body)
	}
	if e.a.organizeRunning.Load() {
		t.Fatal("organize gate left held")
	}
}

func TestAPIOrganizeApplyBusyWhenMatching(t *testing.T) {
	e := newReviewEnv(t)
	e.a.matchRunning.Store(true)
	w := e.do("POST", "/admin/organize/apply", `{"series_id":"x"}`)
	if w.Code != http.StatusConflict {
		t.Fatalf("status = %d: %s", w.Code, w.Body)
	}
	m := decodeMap(t, w.Body.Bytes())
	if m["error"] != "busy" || m["reason"] != "a match run is in progress" {
		t.Fatalf("body = %v", m)
	}
}

func TestAPIOrganizeApplyBusyWhenScanning(t *testing.T) {
	e := newReviewEnv(t)
	e.a.ScanState.StartScan()
	w := e.do("POST", "/admin/organize/apply", `{"series_id":"x"}`)
	if w.Code != http.StatusConflict {
		t.Fatalf("status = %d: %s", w.Code, w.Body)
	}
	if got := decodeMap(t, w.Body.Bytes())["reason"]; got != "a library scan is in progress" {
		t.Fatalf("reason = %v", got)
	}
}

func TestAPIOrganizeApplyReportsEmptyErrors(t *testing.T) {
	e := newReviewEnv(t)
	w := e.do("POST", "/admin/organize/apply", `{"series_id":"nothing-here"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", w.Code, w.Body)
	}
	m := decodeMap(t, w.Body.Bytes())
	if errs, ok := m["errors"].([]any); !ok || len(errs) != 0 {
		t.Fatalf("errors = %v", m["errors"])
	}
	if e.a.organizeRunning.Load() {
		t.Fatal("organize gate left held")
	}
}

func TestAPIOrganizePlanShape(t *testing.T) {
	e := newReviewEnv(t)
	if err := e.st.UpsertSeries(store.Series{ID: "saga-v1", Name: "saga v1", FolderPath: "/lib/saga v1", IssueCount: 1}); err != nil {
		t.Fatal(err)
	}
	if err := e.st.ReplaceIssues("saga-v1", []store.Issue{{ID: "i1", SeriesID: "saga-v1", Filename: "Saga #001 (2012).cbz", Number: "1"}}); err != nil {
		t.Fatal(err)
	}
	if err := e.st.UpsertSeriesMatch(store.SeriesMatch{SeriesID: "saga-v1", Source: store.SourceComicVine, VolumeID: "49019", State: store.MatchStateConfirmed, Method: "manual", UpdatedAt: 1}); err != nil {
		t.Fatal(err)
	}
	if err := e.st.UpsertIssueMatch(store.IssueMatch{IssueID: "i1", Source: store.SourceComicVine, UpstreamID: "317966", State: store.MatchStateConfirmed, Method: "manual"}); err != nil {
		t.Fatal(err)
	}
	if err := e.st.SaveRenameTemplates(map[string]string{"default": "{series} #{number:03} ({year})"}); err != nil {
		t.Fatal(err)
	}

	w := e.do("GET", "/admin/organize/plan", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", w.Code, w.Body)
	}
	var p OrganizePlanJSON
	if err := json.Unmarshal(w.Body.Bytes(), &p); err != nil {
		t.Fatal(err)
	}
	if len(p.Series) != 1 || p.Series[0].SeriesID != "saga-v1" || p.Totals.FolderRenames != 1 {
		t.Fatalf("plan = %+v", p)
	}
	if op := p.Series[0].Ops[0]; op.Kind != "rename_folder" || op.Old != "saga v1" || op.New != "Saga (2012)" {
		t.Fatalf("op = %+v", op)
	}
	if !strings.Contains(w.Body.String(), `"folder_renames":1`) {
		t.Fatalf("body = %s", w.Body)
	}
}

func TestAPIMatchRunStartsOnce(t *testing.T) {
	e := newReviewEnv(t)
	release := make(chan struct{})
	started := make(chan struct{}, 1)
	e.a.runMatch = func(context.Context) error { started <- struct{}{}; <-release; return nil }

	w := e.do("POST", "/admin/match/run", "")
	if w.Code != http.StatusAccepted || decodeMap(t, w.Body.Bytes())["started"] != true {
		t.Fatalf("first run = %d: %s", w.Code, w.Body)
	}
	<-started

	w = e.do("POST", "/admin/match/run", "")
	if w.Code != http.StatusConflict {
		t.Fatalf("second run = %d: %s", w.Code, w.Body)
	}
	if got := decodeMap(t, w.Body.Bytes())["reason"]; got != "a match run is in progress" {
		t.Fatalf("reason = %v", got)
	}

	close(release)
	deadline := time.Now().Add(2 * time.Second)
	for e.a.matchRunning.Load() {
		if time.Now().After(deadline) {
			t.Fatal("matchRunning never released")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestAPIConfirmAllCounts(t *testing.T) {
	e := newReviewEnv(t)
	e.seed(t, "Saga", store.MatchStateHighConfidence, "49019", "317966")
	e.seed(t, "Empty", store.MatchStateHighConfidence, "", "")

	w := e.do("POST", "/admin/match/confirm-all", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", w.Code, w.Body)
	}
	m := decodeMap(t, w.Body.Bytes())
	if m["confirmed"] != float64(1) || m["failed"] != float64(1) || m["total"] != float64(2) {
		t.Fatalf("counts = %v", m)
	}
	if s, _ := m["first_error"].(string); s == "" {
		t.Fatalf("first_error empty: %v", m)
	}
}

func TestAPIUnconfirm(t *testing.T) {
	e := newReviewEnv(t)
	id, _ := e.seed(t, "Saga", store.MatchStateConfirmed, "49019", "317966")

	if w := e.do("POST", "/admin/match/"+id+"/unconfirm", ""); w.Code != http.StatusNoContent {
		t.Fatalf("status = %d: %s", w.Code, w.Body)
	}
	m, err := e.st.GetSeriesMatch(id)
	if err != nil {
		t.Fatal(err)
	}
	if m.State != store.MatchStateHighConfidence {
		t.Fatalf("state = %s", m.State)
	}
	if w := e.do("POST", "/admin/match/nope/unconfirm", ""); w.Code != http.StatusNotFound {
		t.Fatalf("unknown id = %d: %s", w.Code, w.Body)
	}
}

func TestAPISetVolumeRefusedWhenConfirmed(t *testing.T) {
	e := newReviewEnv(t)
	id, _ := e.seed(t, "Saga", store.MatchStateConfirmed, "49019", "317966")
	w := e.do("POST", "/admin/match/"+id+"/volume", `{"volume_id":"49019"}`)
	if w.Code != http.StatusConflict {
		t.Fatalf("status = %d: %s", w.Code, w.Body)
	}
}

func TestAPISetVolumePinsWithoutConfirming(t *testing.T) {
	e := newReviewEnv(t)
	id, _ := e.seed(t, "Saga", store.MatchStateAmbiguous, "", "317966")
	w := e.do("POST", "/admin/match/"+id+"/volume", `{"source":"comicvine","volume_id":"49019"}`)
	if w.Code != http.StatusNoContent {
		t.Fatalf("status = %d: %s", w.Code, w.Body)
	}
	m, err := e.st.GetSeriesMatch(id)
	if err != nil {
		t.Fatal(err)
	}
	if m.VolumeID != "49019" || m.State == store.MatchStateConfirmed {
		t.Fatalf("match = %+v", m)
	}
}

func TestAPIMarkCollectionNoIssueMatches(t *testing.T) {
	e := newReviewEnv(t)
	id, _ := e.seed(t, "Bare", store.MatchStateNoMatch, "", "")
	w := e.do("POST", "/admin/match/"+id+"/collection", "")
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d: %s", w.Code, w.Body)
	}
}

func TestAPIMarkCollection(t *testing.T) {
	e := newReviewEnv(t)
	id, _ := e.seed(t, "Saga", store.MatchStateAmbiguous, "49019", "317966")
	if w := e.do("POST", "/admin/match/"+id+"/collection", ""); w.Code != http.StatusNoContent {
		t.Fatalf("status = %d: %s", w.Code, w.Body)
	}
	m, _ := e.st.GetSeriesMatch(id)
	if m.State != store.MatchStateCollection || m.VolumeID != "" {
		t.Fatalf("match = %+v", m)
	}
}

func TestAPIRepinNeedsTarget(t *testing.T) {
	e := newReviewEnv(t)
	id, issue := e.seed(t, "Saga", store.MatchStateAmbiguous, "49019", "317966")
	w := e.do("POST", "/admin/match/"+id+"/repin", `{"issue_id":"`+issue+`"}`)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d: %s", w.Code, w.Body)
	}
	if got := decodeMap(t, w.Body.Bytes())["error"]; got != "upstream_id or repin_volume required" {
		t.Fatalf("error = %v", got)
	}
}

func TestAPIRepinUpstream(t *testing.T) {
	e := newReviewEnv(t)
	id, issue := e.seed(t, "Saga", store.MatchStateAmbiguous, "49019", "317966")
	w := e.do("POST", "/admin/match/"+id+"/repin", `{"issue_id":"`+issue+`","upstream_id":"317967"}`)
	if w.Code != http.StatusNoContent {
		t.Fatalf("status = %d: %s", w.Code, w.Body)
	}
}

func TestAPIMatchOff(t *testing.T) {
	e := newReviewEnv(t)
	id, issue := e.seed(t, "Saga", store.MatchStateAmbiguous, "49019", "317966")
	e.a.Match = nil
	for _, c := range []struct{ path, body string }{
		{"/admin/match/run", ""},
		{"/admin/match/" + id + "/volume", `{"volume_id":"49019"}`},
		{"/admin/match/" + id + "/repin", `{"issue_id":"` + issue + `","upstream_id":"1"}`},
	} {
		if w := e.do("POST", c.path, c.body); w.Code != http.StatusPreconditionFailed {
			t.Errorf("%s = %d, want 412", c.path, w.Code)
		}
	}
}

func TestAPIScheduleRoundTrip(t *testing.T) {
	e, _, _ := wbEnv(t)
	if w := e.do("PUT", "/admin/scan/schedule", `{"interval":"6h0m0s"}`); w.Code != http.StatusOK {
		t.Fatalf("PUT = %d: %s", w.Code, w.Body)
	}
	w := e.do("GET", "/admin/scan/schedule", "")
	if got := decodeMap(t, w.Body.Bytes())["interval"]; got != "6h0m0s" {
		t.Fatalf("interval = %v", got)
	}
	if got := e.a.Config.Snapshot().ScanInterval; got != "6h0m0s" {
		t.Fatalf("config interval = %q", got)
	}
	e.do("PUT", "/admin/scan/schedule", `{"interval":"off"}`)
	if got := decodeMap(t, e.do("GET", "/admin/scan/schedule", "").Body.Bytes())["interval"]; got != "" {
		t.Fatalf("off interval = %v", got)
	}
}

func TestAPIScheduleRejectsJunk(t *testing.T) {
	e, _, _ := wbEnv(t)
	if w := e.do("PUT", "/admin/scan/schedule", `{"interval":"5s"}`); w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d", w.Code)
	}
}

func TestAPIAddDirValidates(t *testing.T) {
	e, _, _ := wbEnv(t)
	t.Cleanup(func() { store.SetLibraryRoots(nil) })
	for _, dir := range []string{"relative/path", "/no/such/dir/anywhere"} {
		if w := e.do("POST", "/admin/dirs", `{"dir":"`+dir+`"}`); w.Code != http.StatusBadRequest {
			t.Errorf("%s = %d, want 400", dir, w.Code)
		}
	}
	good := t.TempDir()
	w := e.do("POST", "/admin/dirs", `{"dir":"`+good+`"}`)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), good) {
		t.Fatalf("add = %d: %s", w.Code, w.Body)
	}
	if w := e.do("POST", "/admin/dirs", `{"dir":"`+good+`"}`); w.Code != http.StatusBadRequest {
		t.Fatalf("duplicate = %d, want 400", w.Code)
	}
	if w := e.do("GET", "/admin/dirs", ""); !strings.Contains(w.Body.String(), good) {
		t.Fatalf("list = %s", w.Body)
	}
	if w := e.do("DELETE", "/admin/dirs?dir="+good, ""); w.Code != http.StatusOK || strings.Contains(w.Body.String(), good) {
		t.Fatalf("remove = %d: %s", w.Code, w.Body)
	}
}

func TestAPIRemoveLastDir(t *testing.T) {
	e, _, _ := wbEnv(t)
	t.Cleanup(func() { store.SetLibraryRoots(nil) })
	last := e.a.Config.Snapshot().ComicDirs[0]
	if w := e.do("DELETE", "/admin/dirs?dir="+last, ""); w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d: %s", w.Code, w.Body)
	}
}
