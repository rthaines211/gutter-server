package admin

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/rthaines211/gutter-server/match"
	"github.com/rthaines211/gutter-server/store"
)

func offlineAdmin(t *testing.T) (*Admin, *store.Store, string) {
	t.Helper()
	a, st, lib := pipeAdmin(t, nil)
	off := filepath.Join(t.TempDir(), "offline")
	store.SetLibraryRoots([]string{lib, off})
	store.SetOfflineRoots([]string{off})
	t.Cleanup(func() { store.SetLibraryRoots(nil); store.SetOfflineRoots(nil) })
	return a, st, addSeries(t, st, off, "Away (2011)", map[string]string{"Away 001 (2011).cbz": "1"})
}

// A series waiting for the pipeline waits until its folder is back.
func TestPipelineLeavesOfflineSeriesPending(t *testing.T) {
	a, st, id := offlineAdmin(t)
	if err := a.RunPipeline(context.Background()); err != nil {
		t.Fatal(err)
	}
	if ids, _ := st.ListPipelinePending(); len(ids) != 1 || ids[0] != id {
		t.Errorf("pending = %v", ids)
	}
	if m, err := st.GetSeriesMatch(id); err == nil {
		t.Errorf("offline series was scored: %+v", m)
	}
	if runs, _ := st.ListPipelineRuns(1); len(runs) != 0 {
		t.Errorf("a run with nothing to do was recorded: %+v", runs)
	}
}

// Picking a volume from another source drops the issue matches first; with
// the files away they could not be rebuilt.
func TestSetVolumeRefusesOfflineSeries(t *testing.T) {
	a, st, id := offlineAdmin(t)
	issue := store.PathToID("Away (2011)/Away 001 (2011).cbz")
	if err := st.UpsertSeriesMatch(store.SeriesMatch{SeriesID: id, Source: store.SourceGCD, VolumeID: "5", State: store.MatchStateAmbiguous}); err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertIssueMatch(store.IssueMatch{IssueID: issue, Source: store.SourceGCD, UpstreamID: "7", State: store.MatchStateAmbiguous}); err != nil {
		t.Fatal(err)
	}
	if err := a.setVolume(context.Background(), id, store.SourceComicVine, "49019"); !errors.Is(err, match.ErrOffline) {
		t.Errorf("setVolume = %v, want ErrOffline", err)
	}
	if ims, _ := st.ListIssueMatchesForSeries(id); len(ims) != 1 {
		t.Errorf("issue matches = %d, want 1", len(ims))
	}
}
