package admin

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/rthaines211/local-comic-server/store"
)

// JSON admin API under /admin/ (the HTML console stays under /_admin/).

// registerAdminAPI mounts the admin JSON routes; RegisterAPI calls it.
func (a *Admin) registerAdminAPI(mux *http.ServeMux) {
	mux.HandleFunc("POST /admin/match/run", a.apiMatchRun)
	mux.HandleFunc("POST /admin/match/confirm-all", a.apiMatchConfirmAll)
	mux.HandleFunc("POST /admin/match/{id}/unconfirm", a.apiMatchUnconfirm)
	mux.HandleFunc("POST /admin/match/{id}/volume", a.apiMatchVolume)
	mux.HandleFunc("POST /admin/match/{id}/collection", a.apiMatchCollection)
	mux.HandleFunc("POST /admin/match/{id}/repin", a.apiMatchRepin)
	mux.HandleFunc("GET /admin/organize/plan", a.apiOrganizePlan)
	mux.HandleFunc("POST /admin/organize/apply", a.apiOrganizeApply)
	mux.HandleFunc("GET /admin/writeback", a.apiWritebackStatus)
	mux.HandleFunc("PUT /admin/writeback", a.apiWritebackSet)
	mux.HandleFunc("POST /admin/writeback/enqueue", a.apiWritebackEnqueue)
	mux.HandleFunc("GET /admin/scan/schedule", a.apiScheduleGet)
	mux.HandleFunc("PUT /admin/scan/schedule", a.apiScheduleSet)
	mux.HandleFunc("GET /admin/dirs", a.apiDirsList)
	mux.HandleFunc("POST /admin/dirs", a.apiDirsAdd)
	mux.HandleFunc("DELETE /admin/dirs", a.apiDirsRemove)
	mux.HandleFunc("GET /admin/jobs", a.apiJobs)
	mux.HandleFunc("GET /admin/events", a.apiEvents)
	mux.HandleFunc("GET /admin/logs", a.apiLogs)
	mux.HandleFunc("GET /admin/activity", a.apiActivity)
}

// limitParam reads ?limit=, falling back to def and capped at max.
func limitParam(r *http.Request, def, max int) int {
	n, err := strconv.Atoi(r.URL.Query().Get("limit"))
	if err != nil || n <= 0 {
		return def
	}
	return min(n, max)
}

func (a *Admin) apiLogs(w http.ResponseWriter, r *http.Request) {
	n := limitParam(r, 200, 1000)
	type reqJSON struct {
		Time       time.Time `json:"time"`
		Method     string    `json:"method"`
		Path       string    `json:"path"`
		Status     int       `json:"status"`
		DurationMS int64     `json:"duration_ms"`
	}
	out := struct {
		Server   []ServerLogLine `json:"server"`
		Requests []reqJSON       `json:"requests"`
	}{Server: []ServerLogLine{}, Requests: []reqJSON{}}
	if a.ServerLog != nil {
		out.Server = a.ServerLog.Recent(n)
	}
	if a.RequestLog != nil {
		recent := a.RequestLog.Recent(n) // newest first; the API is oldest first like "server"
		for i := len(recent) - 1; i >= 0; i-- {
			e := recent[i]
			out.Requests = append(out.Requests, reqJSON{e.Timestamp, e.Method, e.Path, e.StatusCode, e.Duration.Milliseconds()})
		}
	}
	apiJSON(w, out)
}

func (a *Admin) apiActivity(w http.ResponseWriter, r *http.Request) {
	runs, err := a.Store.ListPipelineRuns(limitParam(r, 100, 500))
	if err != nil {
		apiFail(w, err)
		return
	}
	type eventJSON struct {
		SeriesID   string `json:"series_id"`
		SeriesName string `json:"series_name"`
		Kind       string `json:"kind"`
		Detail     string `json:"detail"`
	}
	type runJSON struct {
		ID            int64       `json:"id"`
		StartedAt     time.Time   `json:"started_at"`
		FinishedAt    time.Time   `json:"finished_at"`
		SeriesCount   int         `json:"series_count"`
		SkippedReason string      `json:"skipped_reason"`
		Attention     bool        `json:"attention"`
		Events        []eventJSON `json:"events"`
	}
	out := struct {
		Runs []runJSON `json:"runs"`
	}{Runs: []runJSON{}}
	for _, run := range runs {
		rj := runJSON{run.ID, time.UnixMilli(run.StartedAt), time.UnixMilli(run.FinishedAt), run.SeriesCount, run.SkippedReason, attention(run), []eventJSON{}}
		for _, e := range run.Events {
			rj.Events = append(rj.Events, eventJSON{e.SeriesID, e.SeriesName, e.Kind, e.Detail})
		}
		out.Runs = append(out.Runs, rj)
	}
	apiJSON(w, out)
}

// apiScheduleGet reports the stored interval in the canonical form the PUT
// accepts; "" is manual.
func (a *Admin) apiScheduleGet(w http.ResponseWriter, r *http.Request) {
	interval := ""
	if a.Config != nil {
		if d, err := time.ParseDuration(a.Config.Snapshot().ScanInterval); err == nil && d > 0 {
			interval = d.String()
		}
	}
	apiJSON(w, map[string]string{"interval": interval})
}

func (a *Admin) apiScheduleSet(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Interval string `json:"interval"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		apiError(w, http.StatusBadRequest, "invalid json body")
		return
	}
	if err := a.setSchedule(body.Interval); err != nil {
		apiError(w, http.StatusBadRequest, err.Error())
		return
	}
	a.apiScheduleGet(w, r)
}

func (a *Admin) apiDirs(w http.ResponseWriter) {
	apiJSON(w, map[string][]string{"dirs": a.Config.Snapshot().ComicDirs})
}

func (a *Admin) apiDirsList(w http.ResponseWriter, r *http.Request) { a.apiDirs(w) }

func (a *Admin) apiDirsAdd(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Dir string `json:"dir"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		apiError(w, http.StatusBadRequest, "invalid json body")
		return
	}
	body.Dir = filepath.Clean(body.Dir)
	if !filepath.IsAbs(body.Dir) {
		apiError(w, http.StatusBadRequest, "dir must be an absolute path")
		return
	}
	if fi, err := os.Stat(body.Dir); err != nil || !fi.IsDir() {
		apiError(w, http.StatusBadRequest, "dir is not a directory")
		return
	}
	if err := a.addDir(body.Dir); err != nil {
		apiError(w, http.StatusBadRequest, err.Error())
		return
	}
	a.apiDirs(w)
}

func (a *Admin) apiDirsRemove(w http.ResponseWriter, r *http.Request) {
	if err := a.removeDir(filepath.Clean(r.URL.Query().Get("dir"))); err != nil {
		apiError(w, http.StatusBadRequest, err.Error())
		return
	}
	a.apiDirs(w)
}

// Organize types carry no JSON tags, so the API maps them to these DTOs.
type OrganizeOpJSON struct {
	Kind    string `json:"kind"`
	IssueID string `json:"issue_id"`
	Old     string `json:"old"`
	New     string `json:"new"`
	Reason  string `json:"reason"`
}

type OrganizeSeriesJSON struct {
	SeriesID   string           `json:"series_id"`
	SeriesName string           `json:"series_name"`
	Ops        []OrganizeOpJSON `json:"ops"`
}

type OrganizePlanJSON struct {
	Series []OrganizeSeriesJSON `json:"series"`
	Totals struct {
		FolderRenames int `json:"folder_renames"`
		Moves         int `json:"moves"`
		Renames       int `json:"renames"`
		Flags         int `json:"flags"`
	} `json:"totals"`
}

func (a *Admin) apiOrganizePlan(w http.ResponseWriter, r *http.Request) {
	if !a.matchingOn(w) {
		return
	}
	plan, err := a.organizer().Plan()
	if err != nil {
		apiFail(w, err)
		return
	}
	out := OrganizePlanJSON{Series: []OrganizeSeriesJSON{}}
	out.Totals.FolderRenames, out.Totals.Moves = plan.FolderRenames, plan.Moves
	out.Totals.Renames, out.Totals.Flags = plan.Renames, plan.Flags
	for _, sp := range plan.Series {
		s := OrganizeSeriesJSON{SeriesID: sp.SeriesID, SeriesName: sp.SeriesName, Ops: []OrganizeOpJSON{}}
		for _, op := range sp.Ops {
			s.Ops = append(s.Ops, OrganizeOpJSON{string(op.Kind), op.IssueID, op.Old, op.New, op.Reason})
		}
		out.Series = append(out.Series, s)
	}
	apiJSON(w, out)
}

func (a *Admin) apiOrganizeApply(w http.ResponseWriter, r *http.Request) {
	if !a.matchingOn(w) {
		return
	}
	var body struct {
		SeriesID string `json:"series_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.SeriesID == "" {
		apiError(w, http.StatusBadRequest, "series_id required")
		return
	}
	rep, err := a.applyOrganize(body.SeriesID)
	if errors.Is(err, ErrBusy) {
		apiBusy(w, a.busyReason())
		return
	}
	if err != nil {
		apiFail(w, err)
		return
	}
	errs := rep.Errors
	if errs == nil {
		errs = []string{}
	}
	apiJSON(w, map[string]any{"applied": rep.Applied, "skipped": rep.Skipped, "errors": errs})
}

// apiBusy reports a refused file-mutating action: 409 with the holder's name.
func apiBusy(w http.ResponseWriter, reason string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusConflict)
	json.NewEncoder(w).Encode(map[string]string{"error": "busy", "reason": reason})
}

func (a *Admin) apiMatchRun(w http.ResponseWriter, r *http.Request) {
	if !a.matchingOn(w) {
		return
	}
	if !a.startMatchRun() {
		apiBusy(w, a.busyReason())
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	json.NewEncoder(w).Encode(map[string]bool{"started": true})
}

func (a *Admin) apiMatchConfirmAll(w http.ResponseWriter, r *http.Request) {
	res, err := a.confirmAll()
	if err != nil {
		apiFail(w, err)
		return
	}
	apiJSON(w, res)
}

func (a *Admin) apiMatchUnconfirm(w http.ResponseWriter, r *http.Request) {
	if err := a.unconfirm(r.PathValue("id")); err != nil {
		apiFail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// apiMatchVolume pins a volume without confirming; the review deck's
// /review/{id}/volume pins and confirms.
func (a *Admin) apiMatchVolume(w http.ResponseWriter, r *http.Request) {
	if !a.matchingOn(w) {
		return
	}
	var body struct {
		Source   string `json:"source"`
		VolumeID string `json:"volume_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.VolumeID == "" {
		apiError(w, http.StatusBadRequest, "volume_id required")
		return
	}
	if body.Source == "" {
		body.Source = store.SourceComicVine
	}
	if err := a.setVolume(r.Context(), r.PathValue("id"), body.Source, body.VolumeID); err != nil {
		apiFail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *Admin) apiMatchCollection(w http.ResponseWriter, r *http.Request) {
	if err := a.markCollection(r.PathValue("id")); err != nil {
		apiFail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *Admin) apiMatchRepin(w http.ResponseWriter, r *http.Request) {
	if !a.matchingOn(w) {
		return
	}
	var body struct {
		IssueID     string `json:"issue_id"`
		UpstreamID  string `json:"upstream_id"`
		RepinVolume string `json:"repin_volume"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.IssueID == "" {
		apiError(w, http.StatusBadRequest, "issue_id required")
		return
	}
	if err := a.repin(r.PathValue("id"), body.IssueID, body.UpstreamID, body.RepinVolume); err != nil {
		apiFail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
