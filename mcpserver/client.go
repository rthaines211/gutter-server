// Package mcpserver answers Claude's questions about the user's comic
// library by reading it from another gutter-server.
package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/rthaines211/gutter-server/server"
	"github.com/rthaines211/gutter-server/server/admin"
)

// UserError is a message meant to be shown to the user as is.
type UserError string

func (e UserError) Error() string { return string(e) }

const (
	msgNotSet      = "Set your reading server in LCS Settings."
	msgLoading     = "Your library is still loading. Try again in a minute."
	msgKeychain    = "LCS can't read the saved password. Open LCS Settings and save the reading server again."
	msgUnreachable = "Can't reach your reading server at {url}. Is the Mac on your home network or Tailscale?"
	msgChanged     = "Your reading server changed in LCS. Quit Claude and open it again."
	msgPassword    = "The reading server refused the password. Update it in LCS Settings."
	msgNotComics   = "{url} answered, but it isn't a comic server."
	msgNoSeries    = "No series with that id. Use an id from find_series."
	msgQueuesOff   = `Turn on "Let Claude add to your queues" in LCS Settings, under Claude. Nothing was added.`
	msgNoQueues    = "This server is too old for queues. Nothing was added."
	msgRefused     = "The server didn't accept the change. Nothing was added."
	msgUnsure      = "Couldn't confirm it was added. Check your queues before trying again."

	msgMatchesOff   = `Turn on "Let Claude save matches" in LCS Settings, under Claude. Nothing was saved.`
	msgNoMatching   = "This server can't match comics. Nothing was saved."
	msgNotWaiting   = "That series isn't waiting for a match. It's already matched or set aside. Nothing was saved."
	msgOtherGuess   = "The server has a different guess for this series, and changing a guess isn't possible here yet. Use Review in the app. Nothing was saved."
	msgNoPick       = "This series can't be matched here. Use Review in the app. Nothing was saved."
	msgNotFound     = "That match isn't in the results for those search words. Search again. Nothing was saved."
	msgNoIssues     = "The server couldn't fit this series' issues to that match, so it wasn't confirmed. Check Review in the app."
	msgMatchRefused = "The server didn't accept the match. Nothing was saved."
	msgNoDetails    = "The server saved a match, but the series' details don't fit the one you allowed. Check the series in the app."
	msgMatchUnsure  = "Couldn't confirm it was saved. Check Review in the app before trying again."
)

// Client talks to a reading server. PutQueue and SaveMatch are its only calls
// that change anything; every other one is a GET.
type Client struct {
	baseURL, password string
	http              *http.Client
}

func NewClient(baseURL, password string) *Client {
	return &Client{baseURL: baseURL, password: password, http: &http.Client{
		Timeout: 4 * time.Minute,
		Transport: &http.Transport{
			DialContext: (&net.Dialer{Timeout: 10 * time.Second}).DialContext,
			// A kept connection that died would use up the 4 minutes, not the 10 s.
			DisableKeepAlives: true,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

func (c *Client) Sync(ctx context.Context, since int64) (*server.SyncResponse, error) {
	var out server.SyncResponse
	if err := c.get(ctx, "/sync?since="+strconv.FormatInt(since, 10), &out); err != nil {
		return nil, err
	}
	if out.ServerTime == 0 {
		return nil, c.msg(msgNotComics)
	}
	return &out, nil
}

func (c *Client) History(ctx context.Context) ([]server.SessionHistoryEntry, error) {
	var out server.StatsHistoryResponse
	if err := c.get(ctx, "/stats/history?page=1&limit=200", &out); err != nil {
		return nil, err
	}
	return out.Sessions, nil
}

func (c *Client) Queues(ctx context.Context) ([]server.QueueResponse, error) {
	var out []server.QueueResponse
	err := c.get(ctx, "/queues", &out)
	return out, err
}

// PutQueue replaces a whole queue, or makes it if the server has none with q's id.
func (c *Client) PutQueue(ctx context.Context, q server.QueueResponse) error {
	body, err := json.Marshal(q) // the server ignores the fields it doesn't take
	if err != nil {
		return UserError(msgRefused)
	}
	req, err := c.request(ctx, http.MethodPut, "/queues/"+url.PathEscape(q.ID), bytes.NewReader(body))
	if err != nil {
		return c.msg(msgNotComics)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return UserError(msgUnsure) // it may have arrived
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusOK:
		return nil
	case resp.StatusCode == http.StatusUnauthorized:
		return c.msg(msgPassword)
	case resp.StatusCode >= 500:
		return UserError(msgUnsure)
	}
	return UserError(msgRefused)
}

// Review lists the series that wait for a match, with the server's guesses.
func (c *Client) Review(ctx context.Context) ([]admin.ReviewItem, error) {
	var out struct {
		Items []admin.ReviewItem `json:"items"`
	}
	err := c.get(ctx, "/review", &out)
	return out.Items, err
}

// SearchMatches gives up to 25 results from each comic database.
func (c *Client) SearchMatches(ctx context.Context, words string) ([]admin.VolumeHit, error) {
	var out []admin.VolumeHit
	err := c.get(ctx, "/review/search?q="+url.QueryEscape(words), &out)
	return out, err
}

// SaveMatch binds a series to exactly this match. The server then writes the
// details into the series' files, if it is set up to.
func (c *Client) SaveMatch(ctx context.Context, seriesID, source, volumeID string) error {
	body, err := json.Marshal(struct {
		Source   string `json:"source"`
		VolumeID string `json:"volume_id"`
	}{source, volumeID})
	if err != nil {
		return UserError(msgMatchRefused)
	}
	req, err := c.request(ctx, http.MethodPost, "/review/"+url.PathEscape(seriesID)+"/volume", bytes.NewReader(body))
	if err != nil {
		return c.msg(msgNotComics)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return UserError(msgMatchUnsure) // it may have arrived
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusNoContent:
		return nil
	case resp.StatusCode == http.StatusUnauthorized:
		return c.msg(msgPassword)
	case resp.StatusCode == http.StatusNotFound, resp.StatusCode == http.StatusConflict:
		return UserError(msgNotWaiting)
	case resp.StatusCode == http.StatusPreconditionFailed:
		return UserError(msgNoMatching)
	case resp.StatusCode >= 500: // it may have saved the match before it failed
		return UserError(msgMatchUnsure)
	case resp.StatusCode == http.StatusBadRequest:
		var e struct {
			Error string `json:"error"`
		}
		json.NewDecoder(resp.Body).Decode(&e)
		if strings.Contains(e.Error, admin.ErrNoVolume.Error()) {
			return UserError(msgNoIssues)
		}
	}
	return UserError(msgMatchRefused)
}

// msg fills in the address. An address with a login, query or fragment in it
// is not echoed, so a password typed there never reaches a message.
func (c *Client) msg(m string) UserError {
	addr := c.baseURL
	if strings.ContainsAny(addr, "@?#") {
		addr = "the saved address"
	}
	return UserError(strings.ReplaceAll(m, "{url}", addr))
}

func (c *Client) request(ctx context.Context, method, pathAndQuery string, body io.Reader) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+pathAndQuery, body)
	if err != nil {
		return nil, err
	}
	req.SetBasicAuth("lcs", c.password)
	req.Header.Set("X-Device-ID", "claude-lcs")
	req.Header.Set("X-Device-Name", "Claude (LCS)")
	return req, nil
}

func (c *Client) get(ctx context.Context, pathAndQuery string, out any) error {
	req, err := c.request(ctx, http.MethodGet, pathAndQuery, nil)
	if err != nil {
		return c.msg(msgNotComics)
	}
	// Transport errors are never passed on: they can quote the request.
	resp, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return c.msg(msgUnreachable)
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusUnauthorized:
		return c.msg(msgPassword)
	case resp.StatusCode >= 500: // a proxy's 502/503 means the server is away
		return c.msg(msgUnreachable)
	case resp.StatusCode == http.StatusNotFound && pathAndQuery == "/queues":
		return UserError(msgNoQueues)
	case strings.HasPrefix(pathAndQuery, "/review") &&
		(resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusPreconditionFailed):
		return UserError(msgNoMatching)
	case resp.StatusCode != http.StatusOK:
		return c.msg(msgNotComics)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return c.msg(msgUnreachable)
	}
	if json.Unmarshal(body, out) != nil {
		return c.msg(msgNotComics)
	}
	return nil
}
