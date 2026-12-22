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
	"syscall"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// mcpCommand is the real binary with -mcp, reading the server at url, with
// none of this machine's GUTTER_* or LCS_* settings.
func mcpCommand(ctx context.Context, dir, url, pw string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, os.Args[0], "-mcp")
	cmd.Dir = dir
	cmd.Env = append(slices.DeleteFunc(os.Environ(), func(e string) bool {
		return strings.HasPrefix(e, "GUTTER_") || strings.HasPrefix(e, "LCS_")
	}), "GUTTER_TEST_RUN_SERVER=1", "LCS_READING_URL="+url, "LCS_READING_PASSWORD="+pw)
	return cmd
}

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
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	var stderr bytes.Buffer
	cmd := mcpCommand(ctx, dir, fake.URL, pw)
	cmd.Stderr = &stderr

	client := mcp.NewClient(&mcp.Implementation{Name: "t", Version: "1"}, nil)
	// A hang is signalled well after the 5 s allowed below, so it can't pass.
	session, err := client.Connect(ctx, &mcp.CommandTransport{Command: cmd, TerminateDuration: 15 * time.Second}, nil)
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

// A quit signal ends it at once and cleanly, even while its input is open.
func TestMCPEndsOnSIGTERM(t *testing.T) {
	asked := make(chan struct{}, 2)
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked <- struct{}{}
		w.Write([]byte(`{"server_time":1}`))
	}))
	defer fake.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second) // then it is killed
	defer cancel()
	var stdout, stderr bytes.Buffer
	cmd := mcpCommand(ctx, t.TempDir(), fake.URL, "pw")
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer stdin.Close()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-asked: // it is up, and listening for signals
	case <-ctx.Done():
	}
	start := time.Now()
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Errorf("exit: %v\n%s", err, stderr.String())
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("took %v to end", d)
	}
	if stdout.Len() != 0 {
		t.Errorf("standard output: %q", stdout.String())
	}
}
