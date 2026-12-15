package admin

import (
	"encoding/json"
	"net/http"

	"github.com/rthaines211/gutter-server/store"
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
