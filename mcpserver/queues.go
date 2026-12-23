package mcpserver

import (
	"context"
	"crypto/rand"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/rthaines211/gutter-server/server"
)

// claudeQueue is the only queue the tool makes.
const claudeQueue = "From Claude"

type queueSeries struct {
	ID    string `json:"id"`
	Name  string `json:"name" jsonschema:"with the year in brackets when there is one"`
	State string `json:"state" jsonschema:"unread, in_progress or finished"`
}

type queueInfo struct {
	Name   string        `json:"name"`
	Series []queueSeries `json:"series,omitempty" jsonschema:"in reading order"`
}

type queuesOut struct {
	Queues []queueInfo `json:"queues,omitempty"`
}

func (t *tools) queues(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, queuesOut, error) {
	var out queuesOut
	snap, err := t.snapshot(ctx)
	if err != nil {
		return nil, out, err
	}
	queues, err := t.lib.c.Queues(ctx)
	if err != nil {
		return nil, out, err
	}
	for _, q := range queues {
		info := queueInfo{Name: q.Name}
		for _, id := range q.SeriesIDs {
			if i := snap.index(id); i >= 0 {
				s, _ := describe(snap, &snap.Series[i])
				info.Series = append(info.Series, queueSeries{id, seriesLabel(&snap.Series[i]), s.State})
			}
		}
		out.Queues = append(out.Queues, info)
	}
	return nil, out, nil
}

type addIn struct {
	SeriesID   string `json:"series_id" jsonschema:"a series id from another tool's answer"`
	SeriesName string `json:"series_name" jsonschema:"the series' name, with its year in brackets when there is one: Batman (2016)"`
	Queue      string `json:"queue" jsonschema:"one of the person's queues, or From Claude"`
}

type addOut struct {
	Series       string `json:"series"`
	Queue        string `json:"queue"`
	AlreadyThere bool   `json:"already_there,omitempty" jsonschema:"true when it was in the queue before, so nothing changed"`
	Position     int    `json:"position" jsonschema:"its place in the queue, counted from 1"`
}

func (t *tools) addToQueue(ctx context.Context, _ *mcp.CallToolRequest, in addIn) (*mcp.CallToolResult, addOut, error) {
	var out addOut
	if err := t.mayAddToQueue(); err != nil {
		return nil, out, err
	}
	snap, err := t.snapshot(ctx)
	if err != nil {
		return nil, out, err
	}
	i := snap.index(in.SeriesID)
	if i < 0 {
		return nil, out, UserError(msgNoSeries)
	}
	// Claude's prompt shows the name, so it has to be the series that is added.
	label := seriesLabel(&snap.Series[i])
	if !sameName(label, in.SeriesName) {
		return nil, out, UserError("That id is " + label + ". Nothing was added.")
	}

	// The server replaces whole queues: two adds at once would lose one. Claude
	// runs two copies of this program, so the lock is on the switch's file.
	lock, err := os.Open(t.switchFile())
	if err != nil {
		return nil, out, UserError(msgQueuesOff)
	}
	defer lock.Close() // also unlocks
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return nil, out, UserError(msgRefused)
	}
	queues, err := t.lib.c.Queues(ctx)
	if err != nil {
		return nil, out, err
	}
	q, err := pickQueue(queues, in.Queue)
	if err != nil {
		return nil, out, err
	}
	out = addOut{Series: label, Queue: q.Name}
	if at := slices.Index(q.SeriesIDs, in.SeriesID); at >= 0 {
		out.AlreadyThere, out.Position = true, at+1
		return nil, out, nil
	}
	q.SeriesIDs = append(q.SeriesIDs, in.SeriesID)
	// Again: the switch or the server may have changed while this waited.
	if err := t.mayAddToQueue(); err != nil {
		return nil, addOut{}, err
	}
	if err := t.lib.c.PutQueue(ctx, q); err != nil {
		return nil, addOut{}, err
	}
	queues, err = t.lib.c.Queues(ctx)
	if err == nil {
		for _, now := range queues {
			if now.ID == q.ID {
				out.Position = slices.Index(now.SeriesIDs, in.SeriesID) + 1
			}
		}
	}
	if out.Position == 0 {
		return nil, addOut{}, UserError(msgUnsure)
	}
	return nil, out, nil
}

// mayAddToQueue returns why Claude can't add to a queue now, or nil. LCS makes
// and removes the file, so its switch works on a helper that is already running.
func (t *tools) mayAddToQueue() error {
	if err := t.cfg.check(); err != nil {
		return err
	}
	if t.cfg.Dir != "" {
		if _, err := os.Stat(t.switchFile()); err == nil {
			return nil
		}
	}
	return UserError(msgQueuesOff)
}

func (t *tools) switchFile() string { return filepath.Join(t.cfg.Dir, "allow-queues") }

// pickQueue finds the queue with that name, or makes up a new "From Claude".
func pickQueue(queues []server.QueueResponse, name string) (server.QueueResponse, error) {
	if name = strings.TrimSpace(name); name == "" {
		return server.QueueResponse{}, UserError(`Say which queue. "From Claude" is the usual one. Nothing was added.`)
	}
	var found []server.QueueResponse
	var all []string
	next := 0
	for _, q := range queues {
		all = append(all, q.Name)
		next = max(next, q.Position+1)
		if sameName(q.Name, name) {
			found = append(found, q)
		}
	}
	switch {
	case len(found) == 1:
		return found[0], nil
	case len(found) > 1:
		return server.QueueResponse{}, UserError(fmt.Sprintf("You have more than one queue named \"%s\". Rename one in the app first. Nothing was added.", name))
	case sameName(name, claudeQueue):
		return server.QueueResponse{ID: "q_claude_" + rand.Text(), Name: claudeQueue, Position: next}, nil
	}
	have := "You have no queues."
	if len(all) > 0 {
		have = "Your queues: " + strings.Join(all, ", ") + "."
	}
	return server.QueueResponse{}, UserError(fmt.Sprintf("No queue named \"%s\". %s Nothing was added.", name, have))
}

func sameName(a, b string) bool {
	return strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(b))
}

// seriesLabel tells series with the same name apart: "Batman (2016)".
func seriesLabel(s *server.SyncSeriesResponse) string {
	year := strconv.Itoa(s.Year)
	if s.Year == 0 || strings.Contains(s.Name, year) {
		return s.Name
	}
	return s.Name + " (" + year + ")"
}
