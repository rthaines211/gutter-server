package main

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rthaines211/gutter-server/store"
)

// TestMain runs the real server when a test starts this binary as one.
func TestMain(m *testing.M) {
	if os.Getenv("GUTTER_TEST_RUN_SERVER") == "1" {
		main()
		return
	}
	os.Exit(m.Run())
}

func TestLaunchDirs(t *testing.T) {
	var opened []string
	open := func(b string) (string, error) {
		opened = append(opened, b)
		if b == "bad" {
			return "", errors.New("no such volume")
		}
		return "/Volumes/" + b, nil
	}
	dirs, off, err := launchDirs([]string{"A"}, []string{"/Volumes/B/"}, open)
	if err != nil || !reflect.DeepEqual(dirs, []string{"/Volumes/A", "/Volumes/B"}) || !reflect.DeepEqual(off, []string{"/Volumes/B"}) {
		t.Errorf("dirs %v, offline %v, err %v", dirs, off, err)
	}
	if !reflect.DeepEqual(opened, []string{"A"}) {
		t.Errorf("opened %v", opened)
	}
	// The same folder both ways: offline wins, so its rows are kept.
	dirs, off, err = launchDirs([]string{"A"}, []string{"/Volumes/A", "/Volumes/A"}, open)
	if err != nil || !reflect.DeepEqual(dirs, []string{"/Volumes/A"}) || !reflect.DeepEqual(off, []string{"/Volumes/A"}) {
		t.Errorf("same folder twice: dirs %v, offline %v, err %v", dirs, off, err)
	}
	// A root we got wrong would scan as removed and prune its series.
	for _, bad := range []string{"", "Comics", "./Comics"} {
		if _, _, err := launchDirs(nil, []string{bad}, open); err == nil {
			t.Errorf("-offline %q accepted", bad)
		}
	}
	if _, _, err := launchDirs([]string{"bad"}, nil, open); err == nil {
		t.Error("a bookmark that doesn't open was accepted")
	}
}

// The real binary, with its only folder offline: it starts, a full scan keeps
// the folder's series, and a page from it is an error.
func TestServerStartsWithOfflineFolder(t *testing.T) {
	dir := t.TempDir()
	offline := filepath.Join(dir, "Volumes", "Comics")
	db := filepath.Join(dir, "gutter.db")
	id := store.PathToID("Saga/Saga 001.cbz")
	st, err := store.NewStore(db)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertSeries(store.Series{ID: "saga", Name: "Saga", FolderPath: filepath.Join(offline, "Saga"), IssueCount: 1}); err != nil {
		t.Fatal(err)
	}
	if err := st.ReplaceIssues("saga", []store.Issue{{ID: id, SeriesID: "saga", Filename: "Saga 001.cbz", Number: "1"}}); err != nil {
		t.Fatal(err)
	}
	st.Close()

	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	cfg := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(cfg, []byte(fmt.Sprintf("port: %d\ndb_path: %s\ncover_dir: %s\nwriteback_disabled: true\n",
		port, db, filepath.Join(dir, "covers"))), 0o600); err != nil {
		t.Fatal(err)
	}

	var out strings.Builder
	cmd := exec.Command(os.Args[0], "-config", cfg, "-offline", offline)
	// None of this machine's GUTTER_* settings: they could name a real library.
	cmd.Env = append(slices.DeleteFunc(os.Environ(), func(e string) bool { return strings.HasPrefix(e, "GUTTER_") }),
		"GUTTER_TEST_RUN_SERVER=1", "GUTTER_AUTH=off")
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan struct{})
	go func() { cmd.Wait(); close(exited) }()
	stop := func() { cmd.Process.Kill(); <-exited }
	defer stop()

	client := &http.Client{Timeout: 5 * time.Second}
	base := fmt.Sprintf("http://127.0.0.1:%d", port)
	status := func(method, path string) (int, string) {
		req, _ := http.NewRequest(method, base+path, nil)
		res, err := client.Do(req)
		if err != nil {
			return 0, err.Error()
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(b)
	}
	deadline := time.Now().Add(15 * time.Second)
	for {
		if code, _ := status("GET", "/healthz"); code == 200 {
			break
		}
		select {
		case <-exited:
			t.Fatalf("server exited:\n%s", out.String())
		default:
		}
		if time.Now().After(deadline) {
			stop()
			t.Fatalf("server not healthy:\n%s", out.String())
		}
		time.Sleep(50 * time.Millisecond)
	}
	if code, body := status("GET", "/comics/"+id+"/pages/0"); code != 404 {
		t.Errorf("page = %d %s, want 404", code, body)
	}
	if code, body := status("POST", "/library/refresh"); code >= 300 {
		t.Fatalf("refresh = %d %s", code, body)
	}
	for !func() bool { _, b := status("GET", "/healthz"); return !strings.Contains(b, "none since start") }() {
		if time.Now().After(deadline) {
			t.Fatal("scan never finished")
		}
		time.Sleep(50 * time.Millisecond)
	}
	if _, body := status("GET", "/library"); !strings.Contains(body, `"saga"`) {
		t.Errorf("series gone after a scan: %s", body)
	}
}
