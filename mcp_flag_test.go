package main

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The real binary with -mcp, in an empty folder, against a fake reading
// server: it answers, touches nothing, keeps the password off standard error
// and ends when its input closes.
func TestMCPFlag(t *testing.T) {
	const pw = "s3cret-reading-pw"
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/sync" {
			w.Write([]byte(`{"server_time":1,"series":[],"progress":[],"series_ids":[],"progress_ids":[]}`))
			return
		}
		w.Write([]byte(`{"sessions":[]}`))
	}))
	defer fake.Close()

	dir := t.TempDir()
	var stderr bytes.Buffer
	cmd := exec.Command(os.Args[0], "-mcp")
	cmd.Dir = dir
	// None of this machine's GUTTER_* or LCS_* settings.
	cmd.Env = append(slices.DeleteFunc(os.Environ(), func(e string) bool {
		return strings.HasPrefix(e, "GUTTER_") || strings.HasPrefix(e, "LCS_")
	}), "GUTTER_TEST_RUN_SERVER=1", "LCS_READING_URL="+fake.URL, "LCS_READING_PASSWORD="+pw)
	cmd.Stderr = &stderr

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	client := mcp.NewClient(&mcp.Implementation{Name: "t", Version: "1"}, nil)
	session, err := client.Connect(ctx, &mcp.CommandTransport{Command: cmd, TerminateDuration: 5 * time.Second}, nil)
	if err != nil {
		t.Fatalf("connect: %v\n%s", err, stderr.String())
	}
	res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "reading_overview"})
	if err != nil || res.IsError {
		t.Fatalf("reading_overview: %v %+v", err, res)
	}

	// Close ends input; the process must exit 0 on its own, not be signalled.
	start := time.Now()
	if err := session.Close(); err != nil {
		t.Errorf("close: %v\n%s", err, stderr.String())
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("took %v to end after input closed", d)
	}
	if code := cmd.ProcessState.ExitCode(); code != 0 {
		t.Errorf("exit code %d, want 0", code)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("folder not empty: %v", entries)
	}
	if strings.Contains(stderr.String(), pw) {
		t.Errorf("password in standard error:\n%s", stderr.String())
	}
}
