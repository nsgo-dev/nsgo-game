package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/httpfetch"
)

// Client defaults matching the self-hosted leaderboard service contract.
const (
	// DefaultAudience is the default account token audience accepted by the self-hosted leaderboard service.
	DefaultAudience = "leaderboard"
	// DefaultLimit is the number of entries Top returns when TopOptions.Limit is zero.
	DefaultLimit = 25
	// DefaultRadius is the number of entries Around returns on each side when AroundOptions.Radius is zero.
	DefaultRadius = 5
	// DefaultMaxResponseBytes is the default cap on a single HTTP response body (4 MiB, httpfetch.DefaultMaxResponseBytes).
	DefaultMaxResponseBytes = httpfetch.DefaultMaxResponseBytes
	// AllTimePeriod is the period ID of an all-time board.
	AllTimePeriod = "all"
)

// Options configures New.
type Options struct {
	// URL is the base URL of the self-hosted leaderboard service, such as "https://scores.example.com".
	// It must use https, except on a loopback host (localhost, 127.0.0.1, ::1) during development. Required.
	URL string
	// Token returns a current bearer token from the account service for the leaderboard service's audience
	// (DefaultAudience by default), compatible with liveops.Account.Token. Required.
	Token func(ctx context.Context) (string, error)
	// Transport executes HTTP requests. When nil, New uses DefaultTransport(): net/http on native targets
	// and the browser's fetch API on js/wasm.
	Transport Transport
	// MaxResponseBytes caps the size of a single response body; zero uses DefaultMaxResponseBytes.
	MaxResponseBytes int64
	// Now provides the clock for parsing HTTP-date Retry-After headers; nil uses time.Now.
	Now func() time.Time
}

// Period is one stretch of a board between resets.
type Period struct {
	// ID names the period ("all" for all-time boards, "YYYY-MM" for monthly, "YYYYMMDDTHHMMSSZ" for a manual reset, or "YYYY-MM-DD").
	ID string
	// Start is when the period starts (UTC instant); zero for an all-time board.
	Start time.Time
	// End is when the next period starts (UTC instant); zero for an all-time board.
	End time.Time
}

// Entry is an account's ranked place on a board.
type Entry struct {
	// Rank is the 1-based overall rank in the period.
	Rank int
	// Account is the account ID.
	Account string
	// Score is the account's score in the period.
	Score int64
	// Subscore is the tie-break score (higher wins ties), if any.
	Subscore int64
	// Metadata is optional JSON metadata retained with the entry.
	Metadata json.RawMessage
	// Achieved is when the score was achieved (UTC).
	Achieved time.Time
}

// Board describes a configured leaderboard and its readable periods.
type Board struct {
	// Name is the board's key in URLs.
	Name string
	// Order is the sort direction ("descending" or "ascending").
	Order string
	// Operator is the submission operator ("best", "set", "increment", "decrement"), or "" (meaning "best").
	Operator string
	// MetadataMaxBytes is the maximum metadata payload size in bytes (0 means the service default, 4096).
	MetadataMaxBytes int
	// Reset is the reset cadence ("allTime", "daily", "weekly", "monthly").
	Reset string
	// Validation is "signed" when submissions require a game server proof, or "" otherwise.
	Validation string
	// Current is the period scores count in now.
	Current Period
	// Previous lists readable earlier periods, newest first.
	Previous []Period
}

// Submission is a score sent to Client.Submit.
type Submission struct {
	// Score is the score to submit.
	Score int64
	// Subscore optionally breaks ties between equal scores (higher wins).
	Subscore int64
	// Metadata is an optional JSON object stored with the resulting entry.
	Metadata json.RawMessage
	// Proof is a game server's ProofSigner proof; required on boards with validation "signed".
	Proof string
}

// SubmitResult is the outcome of Client.Submit.
type SubmitResult struct {
	// Period is the period the score counted in.
	Period Period
	// Entry is the caller's resulting entry after the submission.
	Entry Entry
	// Total is the number of ranked accounts in the period.
	Total int
	// Improved reports whether the submission became the account's new best in the period.
	Improved bool
}

// Page is a ranked slice of entries returned by Top, Around, or Friends.
type Page struct {
	// Board is the board name.
	Board string
	// Period is the period the entries belong to.
	Period Period
	// Total is the total number of ranked accounts in the period.
	Total int
	// Entries are the returned entries in rank order.
	Entries []Entry
}

// TopOptions configures Client.Top. The zero value fetches the first DefaultLimit (25) entries of the current period.
type TopOptions struct {
	// Period selects the period: "" or "current" for the current period, "previous" for the prior period, or a kept period ID.
	Period string
	// Offset is the 0-based starting offset (rank offset+1).
	Offset int
	// Limit is the maximum number of entries to return; 0 uses the server default (DefaultLimit).
	Limit int
}

// AroundOptions configures Client.Around. The zero value fetches the current period with DefaultRadius (5) entries on each side.
type AroundOptions struct {
	// Period selects the period: "" or "current" for the current period, "previous" for the prior period, or a kept period ID.
	Period string
	// Radius is how many entries to include on each side of the caller; 0 uses the server default (DefaultRadius).
	// To fetch only the caller's own entry (radius=0), call Client.Rank.
	Radius int
}

// FriendsOptions configures Client.Friends. The zero value queries the current period.
type FriendsOptions struct {
	// Period selects the period: "" or "current" for the current period, "previous" for the prior period, or a kept period ID.
	Period string
}

// Client talks to a self-hosted leaderboard service over HTTP. It is safe for concurrent use.
type Client struct {
	base             string
	token            func(context.Context) (string, error)
	transport        Transport
	maxResponseBytes int64
	now              func() time.Time
}

// StaticToken returns a Token source for Options.Token that always returns token.
func StaticToken(token string) func(context.Context) (string, error) {
	return func(context.Context) (string, error) {
		return token, nil
	}
}

// New validates opts and returns a Client for the self-hosted leaderboard service.
func New(opts Options) (*Client, error) {
	if opts.Token == nil {
		return nil, errors.New("leaderboard client: Token source is required")
	}
	if opts.URL != strings.TrimSpace(opts.URL) || containsControl(opts.URL) || strings.ContainsAny(opts.URL, "?#") {
		return nil, fmt.Errorf("leaderboard client: URL %q is not a base URL such as https://scores.example.com", opts.URL)
	}
	u, err := url.Parse(opts.URL)
	if err != nil || u.Hostname() == "" || u.User != nil || u.ForceQuery || u.RawQuery != "" || u.Fragment != "" {
		return nil, fmt.Errorf("leaderboard client: URL %q is not a base URL such as https://scores.example.com", opts.URL)
	}
	if u.Scheme != "https" && !(u.Scheme == "http" && isLoopback(u.Hostname())) {
		return nil, fmt.Errorf("leaderboard client: URL %q must use https", opts.URL)
	}
	u.Path, u.RawPath = strings.TrimRight(u.Path, "/"), strings.TrimRight(u.RawPath, "/")

	if opts.MaxResponseBytes < 0 {
		return nil, fmt.Errorf("leaderboard client: negative MaxResponseBytes %d", opts.MaxResponseBytes)
	}
	maxBytes := opts.MaxResponseBytes
	if maxBytes == 0 {
		maxBytes = DefaultMaxResponseBytes
	}
	tr := opts.Transport
	if tr == nil {
		tr = DefaultTransport()
	}
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	return &Client{
		base:             u.String(),
		token:            opts.Token,
		transport:        tr,
		maxResponseBytes: maxBytes,
		now:              nowFn,
	}, nil
}

func isLoopback(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	addr, err := netip.ParseAddr(host)
	return err == nil && addr.Zone() == "" && !addr.Is4In6() && addr.IsLoopback()
}

func containsControl(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0) {
			return true
		}
	}
	return false
}

func validBearerToken(tok string) bool {
	if tok == "" {
		return false
	}
	for i := 0; i < len(tok); i++ {
		if tok[i] < 0x21 || tok[i] > 0x7e {
			return false
		}
	}
	return true
}

// Boards returns every declared board in configuration order, along with its current and readable earlier periods.
func (c *Client) Boards(ctx context.Context) ([]Board, error) {
	var raw boardsResponseJSON
	if err := c.doJSON(ctx, "GET", "/v1/boards", nil, &raw); err != nil {
		return nil, err
	}
	boards := make([]Board, 0, len(raw.Boards))
	for _, b := range raw.Boards {
		cur, err := decodePeriod(b.Current)
		if err != nil {
			return nil, fmt.Errorf("leaderboard client: decode board %q current period: %w", b.Name, err)
		}
		prev := make([]Period, 0, len(b.Previous))
		for _, p := range b.Previous {
			dp, err := decodePeriod(p)
			if err != nil {
				return nil, fmt.Errorf("leaderboard client: decode board %q previous period: %w", b.Name, err)
			}
			prev = append(prev, dp)
		}
		boards = append(boards, Board{
			Name:             b.Name,
			Order:            b.Order,
			Operator:         b.Operator,
			MetadataMaxBytes: b.MetadataMaxBytes,
			Reset:            b.Reset,
			Validation:       b.Validation,
			Current:          cur,
			Previous:         prev,
		})
	}
	return boards, nil
}

// Submit submits sub to board for the bearer token's account and returns the resulting rank and whether it improved the account's best.
func (c *Client) Submit(ctx context.Context, board string, sub Submission) (SubmitResult, error) {
	bp, err := boardPath(board)
	if err != nil {
		return SubmitResult{}, err
	}
	score := sub.Score
	reqBody := scoreRequestJSON{
		Score:    &score,
		Subscore: sub.Subscore,
		Metadata: sub.Metadata,
		Proof:    sub.Proof,
	}
	var raw resultResponseJSON
	if err := c.doJSON(ctx, "POST", bp+"/scores", reqBody, &raw); err != nil {
		return SubmitResult{}, err
	}
	period, err := decodePeriod(raw.Period)
	if err != nil {
		return SubmitResult{}, fmt.Errorf("leaderboard client: decode submit period: %w", err)
	}
	entry, err := decodeEntry(raw.Entry)
	if err != nil {
		return SubmitResult{}, fmt.Errorf("leaderboard client: decode submit entry: %w", err)
	}
	return SubmitResult{
		Period:   period,
		Entry:    entry,
		Total:    raw.Total,
		Improved: raw.Improved,
	}, nil
}

// Top fetches top-ranked entries of board according to opts.
func (c *Client) Top(ctx context.Context, board string, opts TopOptions) (Page, error) {
	bp, err := boardPath(board)
	if err != nil {
		return Page{}, err
	}
	q := url.Values{}
	if opts.Period != "" {
		q.Set("period", opts.Period)
	}
	if opts.Offset != 0 {
		q.Set("offset", strconv.Itoa(opts.Offset))
	}
	if opts.Limit != 0 {
		q.Set("limit", strconv.Itoa(opts.Limit))
	}
	return c.getPage(ctx, withQuery(bp+"/top", q))
}

// Around fetches the caller's entry with up to opts.Radius entries on each side.
// It returns an error wrapping ErrNotRanked when the caller has no score in the period.
func (c *Client) Around(ctx context.Context, board string, opts AroundOptions) (Page, error) {
	bp, err := boardPath(board)
	if err != nil {
		return Page{}, err
	}
	q := url.Values{}
	if opts.Period != "" {
		q.Set("period", opts.Period)
	}
	if opts.Radius != 0 {
		q.Set("radius", strconv.Itoa(opts.Radius))
	}
	return c.getPage(ctx, withQuery(bp+"/around", q))
}

// Rank fetches only the caller's own entry in board's period (via GET /v1/boards/{board}/around?radius=0).
// It returns an error wrapping ErrNotRanked when the caller has no score in the period.
func (c *Client) Rank(ctx context.Context, board, period string) (Entry, error) {
	bp, err := boardPath(board)
	if err != nil {
		return Entry{}, err
	}
	q := url.Values{}
	if period != "" {
		q.Set("period", period)
	}
	q.Set("radius", "0")
	page, err := c.getPage(ctx, withQuery(bp+"/around", q))
	if err != nil {
		return Entry{}, err
	}
	if len(page.Entries) == 0 {
		return Entry{}, ErrNotRanked
	}
	return page.Entries[0], nil
}

// Friends looks up ranked entries for accounts in board's period.
// Duplicate account IDs are ignored by the service; accounts without a score in the period are omitted.
func (c *Client) Friends(ctx context.Context, board string, accounts []string, opts FriendsOptions) (Page, error) {
	bp, err := boardPath(board)
	if err != nil {
		return Page{}, err
	}
	if accounts == nil {
		accounts = []string{}
	}
	q := url.Values{}
	if opts.Period != "" {
		q.Set("period", opts.Period)
	}
	var raw pageResponseJSON
	if err := c.doJSON(ctx, "POST", withQuery(bp+"/friends", q), friendsRequestJSON{Accounts: accounts}, &raw); err != nil {
		return Page{}, err
	}
	return decodePage(raw)
}

func (c *Client) getPage(ctx context.Context, pathAndQuery string) (Page, error) {
	var raw pageResponseJSON
	if err := c.doJSON(ctx, "GET", pathAndQuery, nil, &raw); err != nil {
		return Page{}, err
	}
	return decodePage(raw)
}

func (c *Client) doJSON(ctx context.Context, method, pathAndQuery string, reqBody any, out any) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	tok, err := c.token(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("leaderboard client: token: %w", err)
	}
	if !validBearerToken(tok) {
		return fmt.Errorf("leaderboard client: %w: empty or malformed bearer token", ErrInvalidToken)
	}

	headers := map[string]string{
		"Authorization": "Bearer " + tok,
	}
	var bodyBytes []byte
	if reqBody != nil {
		bodyBytes, err = json.Marshal(reqBody)
		if err != nil {
			return fmt.Errorf("leaderboard client: encode request: %w", err)
		}
		headers["Content-Type"] = "application/json"
	}

	resp, err := c.transport.Do(ctx, Request{
		Method: method,
		URL:    c.base + pathAndQuery,
		Header: headers,
		Body:   bodyBytes,
	}, c.maxResponseBytes)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return decodeAPIError(resp.StatusCode, resp.RetryAfter, resp.Body, c.now())
	}
	if out != nil {
		if err := json.Unmarshal(resp.Body, out); err != nil {
			return fmt.Errorf("leaderboard client: decode response: %w", err)
		}
	}
	return nil
}

func boardPath(board string) (string, error) {
	if board == "" || board == "." || board == ".." {
		return "", fmt.Errorf("leaderboard client: invalid board name %q", board)
	}
	return "/v1/boards/" + url.PathEscape(board), nil
}

func withQuery(path string, q url.Values) string {
	if len(q) == 0 {
		return path
	}
	return path + "?" + q.Encode()
}

// Wire JSON types matching pkg/online/leaderboard/selfhost/http.go and openapi.yaml.

type scoreRequestJSON struct {
	Score    *int64          `json:"score"`
	Subscore int64           `json:"subscore,omitempty"`
	Metadata json.RawMessage `json:"metadata,omitempty"`
	Proof    string          `json:"proof,omitempty"`
}

type friendsRequestJSON struct {
	Accounts []string `json:"accounts"`
}

type periodResponseJSON struct {
	ID    string `json:"id"`
	Start string `json:"start,omitempty"`
	End   string `json:"end,omitempty"`
}

type entryResponseJSON struct {
	Rank     int             `json:"rank"`
	Account  string          `json:"account"`
	Score    int64           `json:"score"`
	Subscore int64           `json:"subscore,omitempty"`
	Metadata json.RawMessage `json:"metadata,omitempty"`
	Achieved string          `json:"achieved"`
}

type boardResponseJSON struct {
	Name             string               `json:"name"`
	Order            string               `json:"order"`
	Operator         string               `json:"operator,omitempty"`
	MetadataMaxBytes int                  `json:"metadataMaxBytes,omitempty"`
	Reset            string               `json:"reset"`
	Validation       string               `json:"validation,omitempty"`
	Current          periodResponseJSON   `json:"current"`
	Previous         []periodResponseJSON `json:"previous"`
}

type boardsResponseJSON struct {
	Boards []boardResponseJSON `json:"boards"`
}

type resultResponseJSON struct {
	Period   periodResponseJSON `json:"period"`
	Entry    entryResponseJSON  `json:"entry"`
	Total    int                `json:"total"`
	Improved bool               `json:"improved"`
}

type pageResponseJSON struct {
	Board   string              `json:"board"`
	Period  periodResponseJSON  `json:"period"`
	Total   int                 `json:"total"`
	Entries []entryResponseJSON `json:"entries"`
}

func decodePeriod(raw periodResponseJSON) (Period, error) {
	p := Period{ID: raw.ID}
	if raw.Start != "" {
		t, err := time.Parse(time.RFC3339Nano, raw.Start)
		if err != nil {
			return Period{}, fmt.Errorf("invalid period start %q: %w", raw.Start, err)
		}
		p.Start = t.UTC()
	}
	if raw.End != "" {
		t, err := time.Parse(time.RFC3339Nano, raw.End)
		if err != nil {
			return Period{}, fmt.Errorf("invalid period end %q: %w", raw.End, err)
		}
		p.End = t.UTC()
	}
	return p, nil
}

func decodeEntry(raw entryResponseJSON) (Entry, error) {
	achieved, err := time.Parse(time.RFC3339Nano, raw.Achieved)
	if err != nil {
		return Entry{}, fmt.Errorf("invalid achieved timestamp %q: %w", raw.Achieved, err)
	}
	var meta json.RawMessage
	if len(raw.Metadata) > 0 && string(raw.Metadata) != "null" {
		meta = append(json.RawMessage(nil), raw.Metadata...)
	}
	return Entry{
		Rank:     raw.Rank,
		Account:  raw.Account,
		Score:    raw.Score,
		Subscore: raw.Subscore,
		Metadata: meta,
		Achieved: achieved.UTC(),
	}, nil
}

func decodePage(raw pageResponseJSON) (Page, error) {
	period, err := decodePeriod(raw.Period)
	if err != nil {
		return Page{}, fmt.Errorf("leaderboard client: decode page period: %w", err)
	}
	entries := make([]Entry, 0, len(raw.Entries))
	for _, e := range raw.Entries {
		de, err := decodeEntry(e)
		if err != nil {
			return Page{}, fmt.Errorf("leaderboard client: decode page entry: %w", err)
		}
		entries = append(entries, de)
	}
	return Page{
		Board:   raw.Board,
		Period:  period,
		Total:   raw.Total,
		Entries: entries,
	}, nil
}
