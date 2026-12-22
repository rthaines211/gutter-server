package match

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/rthaines211/gutter-server/store"
)

// A folder declared offline is no reason to stop the run, and its series are
// not rescored as no_match against files nobody can see.
func TestRunnerLeavesOfflineFolderAlone(t *testing.T) {
	st, err := store.NewStore(t.TempDir() + "/app.db")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	a, b := t.TempDir(), filepath.Join(t.TempDir(), "offline")
	store.SetLibraryRoots([]string{a, b})
	store.SetOfflineRoots([]string{b})
	t.Cleanup(func() { store.SetLibraryRoots(nil); store.SetOfflineRoots(nil) })

	page := []byte("saga-page-one")
	writeCBZ(t, filepath.Join(a, "Saga (2012)", "Saga 001 (2012).cbz"), page)
	for _, s := range []store.Series{
		{ID: "away", Name: "Away (2011)", FolderPath: filepath.Join(b, "Away (2011)"), IssueCount: 1},
		{ID: "moved", Name: "Moved (2010)", FolderPath: filepath.Join(a, "Moved (2010)"), IssueCount: 1},
		{ID: "saga", Name: "Saga (2012)", FolderPath: filepath.Join(a, "Saga (2012)"), IssueCount: 1},
	} {
		if err := st.UpsertSeries(s); err != nil {
			t.Fatal(err)
		}
		if err := st.ReplaceIssues(s.ID, []store.Issue{{ID: s.ID + "-1", SeriesID: s.ID, Filename: s.Name[:4] + " 001 (2012).cbz", Number: "1"}}); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.UpsertSeriesMatch(store.SeriesMatch{SeriesID: "away", Source: store.SourceComicVine, VolumeID: "5", State: store.MatchStateHighConfidence}); err != nil {
		t.Fatal(err)
	}

	r := NewRunner(st, newCVFixture(t, md5hex(page)), []string{a, b}, func() int64 { return 1000 })
	if _, err := r.Run(context.Background()); err != nil {
		t.Fatalf("run aborted: %v", err)
	}
	if m, err := st.GetSeriesMatch("saga"); err != nil || m.State != store.MatchStateHighConfidence {
		t.Errorf("online series not matched: %+v, %v", m, err)
	}
	if m, err := st.GetSeriesMatch("away"); err != nil || m.State != store.MatchStateHighConfidence || m.VolumeID != "5" {
		t.Errorf("offline series rescored: %+v, %v", m, err)
	}
	if err := r.Rematch(context.Background(), "away", store.SourceComicVine, "49019"); !errors.Is(err, ErrOffline) {
		t.Errorf("Rematch = %v, want ErrOffline", err)
	}
	if _, err := os.Stat(b); err == nil {
		t.Error("offline folder was created")
	}
}
