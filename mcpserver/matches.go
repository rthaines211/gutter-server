package mcpserver

import (
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/rthaines211/gutter-server/server"
	"github.com/rthaines211/gutter-server/server/admin"
	"github.com/rthaines211/gutter-server/store"
)

const (
	maxFiles   = 20 // file names shown per series
	searchFull = 25 // the server's limit per comic database
)

// matchInfo is one series in a comic database. The databases number their
// series separately, so an id is only right together with its source.
type matchInfo struct {
	ID         string `json:"id"`
	Match      string `json:"match" jsonschema:"what to give save_match as match"`
	Name       string `json:"name"`
	Year       string `json:"year,omitempty" jsonschema:"the year it started"`
	Publisher  string `json:"publisher,omitempty"`
	IssueCount int    `json:"issue_count,omitempty" jsonschema:"issues in the whole series"`
	Source     string `json:"source" jsonschema:"the database: comicvine or gcd"`
}

type waitingSeries struct {
	ID          string     `json:"id"`
	Name        string     `json:"name" jsonschema:"with the year in brackets when there is one"`
	Files       []string   `json:"files,omitempty" jsonschema:"the comic files' names, 20 at most"`
	FileWarning string     `json:"file_warning" jsonschema:"tell the person this before saving a match"`
	State       string     `json:"state" jsonschema:"likely: the server is fairly sure of its guess. unsure: it isn't. no_match: no guess, so search for one. collection: a folder of separate books, which can't be matched here"`
	Guess       *matchInfo `json:"guess,omitempty"`
}

type waitingOut struct {
	Series []waitingSeries `json:"series,omitempty" jsonschema:"50 at most"`
	Count  int             `json:"count" jsonschema:"how many wait in all"`
}

// ponytail: only the first 50. Add an offset when a library needs it.
func (t *tools) toMatch(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, waitingOut, error) {
	var out waitingOut
	snap, err := t.snapshot(ctx)
	if err != nil {
		return nil, out, err
	}
	items, err := t.lib.c.Review(ctx)
	if err != nil {
		return nil, out, err
	}
	for _, it := range items {
		i := snap.index(it.SeriesID)
		if i < 0 {
			continue
		}
		if out.Count++; out.Count > pageSize {
			continue
		}
		s := &snap.Series[i]
		w := waitingSeries{ID: s.ID, Name: seriesLabel(s), FileWarning: fileWarning(s), State: it.State, Guess: guessOf(it)}
		switch it.State {
		case store.MatchStateHighConfidence:
			w.State = "likely"
		case store.MatchStateAmbiguous:
			w.State = "unsure"
		}
		for _, iss := range s.Issues[:min(len(s.Issues), maxFiles)] {
			w.Files = append(w.Files, path.Base(iss.Name))
		}
		out.Series = append(out.Series, w)
	}
	return nil, out, nil
}

type searchIn struct {
	Words string `json:"words" jsonschema:"words from the series' name"`
}

type searchOut struct {
	Matches []matchInfo `json:"matches,omitempty"`
	More    bool        `json:"more,omitempty" jsonschema:"true when some were left out: use more words"`
}

func (t *tools) searchMatches(ctx context.Context, _ *mcp.CallToolRequest, in searchIn) (*mcp.CallToolResult, searchOut, error) {
	var out searchOut
	if err := t.begin(); err != nil {
		return nil, out, err
	}
	hits, err := t.lib.c.SearchMatches(ctx, strings.TrimSpace(in.Words))
	if err != nil {
		return nil, out, err
	}
	perSource := map[string]int{}
	for _, h := range hits {
		out.Matches = append(out.Matches, hitInfo(h))
		perSource[h.Source]++
		out.More = out.More || perSource[h.Source] >= searchFull
	}
	return nil, out, nil
}

// Everything in saveIn is there for the person: Claude's prompt shows it.
type saveIn struct {
	SeriesID    string `json:"series_id" jsonschema:"a series id from series_to_match"`
	SeriesName  string `json:"series_name" jsonschema:"the series' name from series_to_match, with its year"`
	MatchID     string `json:"match_id" jsonschema:"the match's id, such as comicvine:123"`
	Match       string `json:"match" jsonschema:"the match's text, such as Batman (2016), DC Comics, 85 issues"`
	FoundWith   string `json:"found_with" jsonschema:"the words given to search_matches, or: server's guess"`
	FileWarning string `json:"file_warning" jsonschema:"the series' file_warning, word for word"`
}

type saveOut struct {
	Series string `json:"series"`
	Match  string `json:"match"`
}

func (t *tools) saveMatch(ctx context.Context, _ *mcp.CallToolRequest, in saveIn) (*mcp.CallToolResult, saveOut, error) {
	fail := func(err error) (*mcp.CallToolResult, saveOut, error) { return nil, saveOut{}, err }
	if err := t.mayMatch(); err != nil {
		return fail(err)
	}
	snap, err := t.snapshot(ctx)
	if err != nil {
		return fail(err)
	}
	i := snap.index(in.SeriesID)
	if i < 0 {
		return fail(UserError(msgNoSeries))
	}
	s := &snap.Series[i]
	label := seriesLabel(s)
	if !sameName(label, in.SeriesName) {
		return fail(UserError("That id is " + label + ". Nothing was saved."))
	}
	if w := fileWarning(s); !sameName(w, in.FileWarning) {
		return fail(UserError("The file warning should be: " + w + " Nothing was saved."))
	}
	it, err := t.waitingItem(ctx, in.SeriesID)
	if err != nil {
		return fail(err)
	}
	if it == nil {
		return fail(UserError(msgNotWaiting))
	}
	m, err := t.pickMatch(ctx, it, in)
	if err != nil {
		return fail(err)
	}
	if !sameName(m.Match, in.Match) {
		return fail(UserError("That match is " + m.Match + ". Nothing was saved."))
	}
	// Again: the switch or the server may have changed while this waited.
	if err := t.mayMatch(); err != nil {
		return fail(err)
	}
	if err := t.lib.c.SaveMatch(ctx, in.SeriesID, m.Source, strings.TrimPrefix(m.ID, m.Source+":")); err != nil {
		return fail(err)
	}
	if it, err := t.waitingItem(ctx, in.SeriesID); err != nil || it != nil {
		return fail(UserError(msgMatchUnsure))
	}
	if ok, err := t.hasDetails(ctx, in.SeriesID, m); err != nil {
		return fail(UserError(msgMatchUnsure))
	} else if !ok {
		return fail(UserError(msgNoDetails))
	}
	return nil, saveOut{Series: label, Match: m.Match}, nil
}

// hasDetails says whether the series now carries the match's details. An older
// server also confirms a match that has none of the issues, or another match.
// ponytail: only the year tells two matches apart in /sync.
func (t *tools) hasDetails(ctx context.Context, seriesID string, m matchInfo) (bool, error) {
	all, err := t.lib.c.Sync(ctx, 0) // the whole library: a delta can miss a change made this second
	if err != nil {
		return false, err
	}
	for _, s := range all.Series {
		if s.ID == seriesID {
			year, err := strconv.Atoi(m.Year)
			return s.EnrichmentStatus == "confirmed" && (err != nil || s.StartYear == year), nil
		}
	}
	return false, nil
}

// waitingItem is the series' place on the waiting list, or nil.
func (t *tools) waitingItem(ctx context.Context, seriesID string) (*admin.ReviewItem, error) {
	items, err := t.lib.c.Review(ctx)
	if err != nil {
		return nil, err
	}
	for i := range items {
		if items[i].SeriesID == seriesID {
			return &items[i], nil
		}
	}
	return nil, nil
}

// pickMatch gives the match the server knows by in.MatchID. A series with a
// guess can only take that guess: the server keeps the issues it bound to it.
func (t *tools) pickMatch(ctx context.Context, it *admin.ReviewItem, in saveIn) (matchInfo, error) {
	if g := guessOf(*it); g != nil {
		if g.ID != in.MatchID {
			return matchInfo{}, UserError(msgOtherGuess)
		}
		if !sameName(in.FoundWith, "server's guess") {
			return matchInfo{}, UserError("This match is the server's guess, so found_with should be: server's guess. Nothing was saved.")
		}
		return *g, nil
	}
	if it.State != store.MatchStateNoMatch {
		return matchInfo{}, UserError(msgNoPick)
	}
	hits, err := t.lib.c.SearchMatches(ctx, strings.TrimSpace(in.FoundWith))
	if err != nil {
		return matchInfo{}, err
	}
	for _, h := range hits {
		if m := hitInfo(h); m.ID == in.MatchID {
			return m, nil
		}
	}
	return matchInfo{}, UserError(msgNotFound)
}

func (t *tools) mayMatch() error { return t.allowed("allow-matches", msgMatchesOff) }

// allowed returns why Claude can't make this kind of change now, or nil. LCS
// makes and removes the file, so its switch works on a helper that is already
// running.
func (t *tools) allowed(file, off string) error {
	if err := t.cfg.check(); err != nil {
		return err
	}
	if t.cfg.Dir != "" {
		if _, err := os.Stat(filepath.Join(t.cfg.Dir, file)); err == nil {
			return nil
		}
	}
	return UserError(off)
}

// guessOf is the server's guess, or nil when it has none.
func guessOf(it admin.ReviewItem) *matchInfo {
	if it.GuessVolumeID == "" {
		return nil
	}
	m := hitInfo(admin.VolumeHit{Source: it.GuessSource, VolumeID: it.GuessVolumeID, Name: it.GuessName,
		Year: it.GuessYear, Publisher: it.GuessPublisher, IssueCount: it.GuessIssueCount})
	return &m
}

func hitInfo(h admin.VolumeHit) matchInfo {
	m := matchInfo{ID: h.Source + ":" + h.VolumeID, Name: h.Name, Year: h.Year,
		Publisher: h.Publisher, IssueCount: h.IssueCount, Source: h.Source}
	m.Match = matchLabel(m)
	return m
}

// matchLabel is a match in words: "Batman (2016), DC Comics, 85 issues".
func matchLabel(m matchInfo) string {
	l := m.Name
	if m.Year != "" {
		l += " (" + m.Year + ")"
	}
	if m.Publisher != "" {
		l += ", " + m.Publisher
	}
	switch {
	case m.IssueCount == 1:
		l += ", 1 issue"
	case m.IssueCount > 1:
		l += fmt.Sprintf(", %d issues", m.IssueCount)
	}
	return l
}

// fileWarning says "may": an older server doesn't tell whether it writes files.
func fileWarning(s *server.SyncSeriesResponse) string {
	if len(s.Issues) == 1 {
		return "May rewrite 1 comic file. Undo won't restore it."
	}
	return fmt.Sprintf("May rewrite %d comic files. Undo won't restore them.", len(s.Issues))
}
