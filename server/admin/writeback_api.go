package admin

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/rthaines211/local-comic-server/writeback"
)

// WritebackRunner is the background worker the console starts and stops live.
type WritebackRunner interface {
	Start()
	Stop()
}

var (
	// ErrWritebackLocked: GUTTER_WRITEBACK pins the setting for this process.
	ErrWritebackLocked = errors.New("writeback is set by the GUTTER_WRITEBACK environment variable")
	// ErrReadOnly: the library mount can't be written, so the worker can't run.
	ErrReadOnly = errors.New("the library is read-only")
)

// SetWritebackEnabled starts or stops the worker. persist also saves the
// choice to the config file; main passes false so env and the read-only probe
// never reach the file, and so the env lock does not stop it starting the
// worker. Idempotent.
func (a *Admin) SetWritebackEnabled(on, persist bool) error {
	a.wbMu.Lock()
	defer a.wbMu.Unlock()
	if persist && a.Config != nil && a.Config.WritebackEnvLocked() {
		return ErrWritebackLocked
	}
	// No folders means no roots for the worker, so treat it like read-only.
	if dirs := a.libraryDirs(); on && (len(dirs) == 0 || !writeback.Writable(dirs)) {
		return ErrReadOnly
	}
	if persist && a.Config != nil {
		if err := a.Config.SetWritebackEnabled(on); err != nil {
			return err
		}
	}
	switch {
	case on && a.wbWorker == nil:
		a.wbWorker = a.NewWritebackWorker()
		if wk, ok := a.wbWorker.(*writeback.Worker); ok {
			wk.OnResult = a.writebackResult
		}
		a.wbWorker.Start()
	case !on && a.wbWorker != nil:
		a.wbWorker.Stop()
		a.wbWorker = nil
	}
	return nil
}

// libraryDirs reads the library folders under the config lock, since the
// folder handlers rewrite a.ComicDirs while this runs.
func (a *Admin) libraryDirs() []string {
	if a.Config != nil {
		return a.Config.Snapshot().ComicDirs
	}
	return a.ComicDirs
}

// writebackResult publishes one finished writeback job.
func (a *Admin) writebackResult(comicID string, err error) {
	if err != nil {
		a.Events.Publish("writeback.error", map[string]string{"comic_id": comicID, "error": err.Error()})
		return
	}
	a.Events.Publish("writeback.done", map[string]string{"comic_id": comicID})
}

func (a *Admin) writebackState() (map[string]any, error) {
	counts, err := a.Store.CountWritebackByStatus()
	if err != nil {
		return nil, err
	}
	a.wbMu.Lock()
	on := a.wbWorker != nil
	a.wbMu.Unlock()
	dirs := a.libraryDirs()
	return map[string]any{
		"enabled":    on,
		"writable":   len(dirs) > 0 && writeback.Writable(dirs),
		"env_locked": a.Config != nil && a.Config.WritebackEnvLocked(),
		"counts": map[string]int{
			"pending": counts["pending"], "done": counts["done"], "error": counts["error"],
		},
	}, nil
}

func (a *Admin) apiWritebackStatus(w http.ResponseWriter, r *http.Request) {
	st, err := a.writebackState()
	if err != nil {
		apiFail(w, err)
		return
	}
	apiJSON(w, st)
}

func (a *Admin) apiWritebackSet(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Enabled *bool `json:"enabled"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Enabled == nil {
		apiError(w, http.StatusBadRequest, "enabled required")
		return
	}
	if err := a.SetWritebackEnabled(*body.Enabled, true); errors.Is(err, ErrWritebackLocked) || errors.Is(err, ErrReadOnly) {
		apiError(w, http.StatusConflict, err.Error())
		return
	} else if err != nil {
		apiFail(w, err)
		return
	}
	a.apiWritebackStatus(w, r)
}

func (a *Admin) apiWritebackEnqueue(w http.ResponseWriter, r *http.Request) {
	n, err := a.enqueueWriteback()
	if err != nil {
		apiFail(w, err)
		return
	}
	apiJSON(w, map[string]int{"enqueued": n})
}
