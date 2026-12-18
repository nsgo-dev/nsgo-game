//go:build !js && !wasip1

package pgstore_test

import (
	"context"
	"crypto/rand"
	"database/sql"
	"database/sql/driver"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/liveops/analytics"
	"github.com/nsgo-dev/nsgo-game/pkg/online/liveops/analytics/pgstore"
)

const dsnEnv = "ANALYTICS_POSTGRES_DSN"

func TestOpenHidesBadDSN(t *testing.T) {
	_, err := pgstore.Open(context.Background(), "postgres://user:supersecret@[bad")
	if err == nil || strings.Contains(err.Error(), "supersecret") {
		t.Fatalf("Open with bad DSN = %v", err)
	}
}

func TestPostgresSinkContractWithFakeDriver(t *testing.T) {
	fake := newFakePG()
	db := sql.OpenDB(fake)
	t.Cleanup(func() { _ = db.Close() })

	ctx := context.Background()
	sink, err := pgstore.New(ctx, db)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if !fake.sawJSONB() {
		t.Fatal("expected analytics_events schema to declare JSONB properties")
	}

	t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	t1 := t0.Add(5 * time.Minute)
	batch := []analytics.Record{
		{
			V:          analytics.RecordVersion,
			ReceivedAt: t0,
			Account:    "acct-1",
			Source:     analytics.SourceClient,
			Event: analytics.Event{
				Name:       "level_complete",
				Properties: map[string]any{"level": 3, "won": true},
				Time:       t0,
				Install:    "inst-a",
				Session:    "sess-1",
				Seq:        1,
				AppVersion: "1.2.0",
				Platform:   "ios",
				Locale:     "en-US",
			},
		},
		{
			V:          analytics.RecordVersion,
			ReceivedAt: t0,
			Account:    "acct-1",
			Source:     analytics.SourceServer,
			Event: analytics.Event{
				Name:       "purchase_granted",
				Properties: map[string]any{"sku": "gem_pack", "cents": 499},
				Time:       t1,
			},
		},
	}

	accepted, err := sink.WriteEvents(ctx, batch)
	if err != nil {
		t.Fatalf("WriteEvents first: %v", err)
	}
	if accepted != 2 {
		t.Fatalf("accepted = %d, want 2", accepted)
	}

	// Retry exact same client event (install+seq) plus one new client event.
	retry := []analytics.Record{
		batch[0],
		{
			V:          analytics.RecordVersion,
			ReceivedAt: t1,
			Account:    "acct-1",
			Source:     analytics.SourceClient,
			Event: analytics.Event{
				Name:    "level_complete",
				Time:    t1,
				Install: "inst-a",
				Session: "sess-1",
				Seq:     2,
			},
		},
	}
	accepted, err = sink.WriteEvents(ctx, retry)
	if err != nil {
		t.Fatalf("WriteEvents retry: %v", err)
	}
	if accepted != 1 {
		t.Fatalf("retry accepted = %d, want 1 (duplicate dropped)", accepted)
	}
	if got := fake.eventCount(); got != 3 {
		t.Fatalf("stored events = %d, want 3", got)
	}

	// Profile not found before updates.
	if _, err := sink.Profile(ctx, "acct-1"); !errors.Is(err, analytics.ErrProfileNotFound) {
		t.Fatalf("Profile before update = %v, want ErrProfileNotFound", err)
	}

	// UpdateProfile merges properties and tracks earliest first_seen and latest last_seen.
	p1, err := sink.UpdateProfile(ctx, "acct-1", t1, map[string]any{"tier": "gold", "level": 5})
	if err != nil {
		t.Fatalf("UpdateProfile 1: %v", err)
	}
	if !p1.FirstSeen.Equal(t1) || !p1.LastSeen.Equal(t1) || p1.Properties["tier"] != "gold" {
		t.Fatalf("profile 1 = %+v", p1)
	}
	// Earlier timestamp pulls FirstSeen backward; new key merges while preserving existing keys.
	p2, err := sink.UpdateProfile(ctx, "acct-1", t0, map[string]any{"country": "JP", "level": 6})
	if err != nil {
		t.Fatalf("UpdateProfile 2: %v", err)
	}
	if !p2.FirstSeen.Equal(t0) || !p2.LastSeen.Equal(t1) {
		t.Fatalf("first/last seen = (%v, %v), want (%v, %v)", p2.FirstSeen, p2.LastSeen, t0, t1)
	}
	if p2.Properties["tier"] != "gold" || p2.Properties["country"] != "JP" || p2.Properties["level"] != int64(6) {
		t.Fatalf("merged properties = %#v", p2.Properties)
	}

	gotProfile, err := sink.Profile(ctx, "acct-1")
	if err != nil {
		t.Fatalf("Profile: %v", err)
	}
	if !gotProfile.FirstSeen.Equal(t0) || !gotProfile.LastSeen.Equal(t1) || gotProfile.Properties["tier"] != "gold" {
		t.Fatalf("Profile() = %+v", gotProfile)
	}

	// Seq overflowing int64 must be refused rather than wrapping negative and bypassing ON CONFLICT.
	if _, err := sink.WriteEvents(ctx, []analytics.Record{{
		V:          analytics.RecordVersion,
		ReceivedAt: t0,
		Source:     analytics.SourceClient,
		Event:      analytics.Event{Name: "overflow", Time: t0, Install: "inst-a", Seq: math.MaxInt64 + 1},
	}}); !errors.Is(err, analytics.ErrInvalidContext) {
		t.Fatalf("overflow Seq error = %v, want ErrInvalidContext", err)
	}
}

func TestPostgresLiveIntegration(t *testing.T) {
	dsn := os.Getenv(dsnEnv)
	if dsn == "" {
		t.Skipf("set %s to a Postgres URL to run live Postgres analytics sink tests", dsnEnv)
	}
	ctx := context.Background()
	admin, err := pgstore.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Close() })
	var b [6]byte
	_, _ = rand.Read(b[:])
	schema := "analytics_test_" + hex.EncodeToString(b[:])
	if _, err := admin.DB().ExecContext(ctx, `CREATE SCHEMA `+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = admin.DB().ExecContext(context.Background(), `DROP SCHEMA `+schema+` CASCADE`) })

	u, err := url.Parse(dsn)
	if err != nil || !strings.HasPrefix(u.Scheme, "postgres") {
		t.Fatalf("%s must be a postgres:// URL", dsnEnv)
	}
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()

	sink, err := pgstore.Open(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sink.Close() })

	t0 := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	n, err := sink.WriteEvents(ctx, []analytics.Record{{
		V:          analytics.RecordVersion,
		ReceivedAt: t0,
		Account:    "acct-live",
		Source:     analytics.SourceClient,
		Event:      analytics.Event{Name: "app_open", Install: "i1", Session: "s1", Seq: 1, Time: t0, Properties: map[string]any{"cold": true}},
	}})
	if err != nil || n != 1 {
		t.Fatalf("WriteEvents = (%d, %v), want (1, nil)", n, err)
	}
	n, err = sink.WriteEvents(ctx, []analytics.Record{{
		V:          analytics.RecordVersion,
		ReceivedAt: t0,
		Account:    "acct-live",
		Source:     analytics.SourceClient,
		Event:      analytics.Event{Name: "app_open", Install: "i1", Session: "s1", Seq: 1, Time: t0},
	}})
	if err != nil || n != 0 {
		t.Fatalf("duplicate WriteEvents = (%d, %v), want (0, nil)", n, err)
	}
	p, err := sink.UpdateProfile(ctx, "acct-live", t0, map[string]any{"plan": "pro"})
	if err != nil || p.Properties["plan"] != "pro" {
		t.Fatalf("UpdateProfile = (%+v, %v)", p, err)
	}
}

// fakePG is an in-process PostgreSQL SQL connector for exercising pgstore's
// DDL, ON CONFLICT deduplication and JSONB profile upserts without an external server.
type fakePG struct {
	mu       sync.Mutex
	ddls     []string
	version  int
	hasVer   bool
	events   []fakeEvent
	seen     map[string]struct{}
	profiles map[string]fakeProfile
}

type fakeEvent struct {
	install string
	seq     int64
	props   string
}

type fakeProfile struct {
	first time.Time
	last  time.Time
	props map[string]any
}

func newFakePG() *fakePG {
	return &fakePG{
		seen:     make(map[string]struct{}),
		profiles: make(map[string]fakeProfile),
	}
}

func (f *fakePG) sawJSONB() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, ddl := range f.ddls {
		if strings.Contains(ddl, "analytics_events") && strings.Contains(strings.ToUpper(ddl), "JSONB") {
			return true
		}
	}
	return false
}

func (f *fakePG) eventCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.events)
}

func (f *fakePG) Connect(context.Context) (driver.Conn, error) { return &fakeConn{pg: f}, nil }
func (f *fakePG) Driver() driver.Driver                        { return fakeDriver{pg: f} }

type fakeDriver struct{ pg *fakePG }

func (d fakeDriver) Open(string) (driver.Conn, error) { return &fakeConn{pg: d.pg}, nil }

type fakeConn struct{ pg *fakePG }

func (c *fakeConn) Prepare(query string) (driver.Stmt, error) {
	return &fakeStmt{pg: c.pg, query: query}, nil
}
func (c *fakeConn) Close() error              { return nil }
func (c *fakeConn) Begin() (driver.Tx, error) { return fakeTx{}, nil }
func (c *fakeConn) BeginTx(context.Context, driver.TxOptions) (driver.Tx, error) {
	return fakeTx{}, nil
}

func (c *fakeConn) ExecContext(_ context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	return c.pg.exec(query, args)
}

func (c *fakeConn) QueryContext(_ context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	return c.pg.query(query, args)
}

type fakeTx struct{}

func (fakeTx) Commit() error   { return nil }
func (fakeTx) Rollback() error { return nil }

type fakeStmt struct {
	pg    *fakePG
	query string
}

func (s *fakeStmt) Close() error  { return nil }
func (s *fakeStmt) NumInput() int { return -1 }
func (s *fakeStmt) Exec(args []driver.Value) (driver.Result, error) {
	nv := make([]driver.NamedValue, len(args))
	for i, a := range args {
		nv[i] = driver.NamedValue{Ordinal: i + 1, Value: a}
	}
	return s.pg.exec(s.query, nv)
}
func (s *fakeStmt) Query(args []driver.Value) (driver.Rows, error) {
	nv := make([]driver.NamedValue, len(args))
	for i, a := range args {
		nv[i] = driver.NamedValue{Ordinal: i + 1, Value: a}
	}
	return s.pg.query(s.query, nv)
}

func (f *fakePG) exec(query string, args []driver.NamedValue) (driver.Result, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	q := strings.TrimSpace(query)
	switch {
	case strings.HasPrefix(q, "SELECT pg_advisory_xact_lock"):
		return driver.RowsAffected(0), nil
	case strings.HasPrefix(q, "CREATE TABLE"), strings.HasPrefix(q, "CREATE UNIQUE INDEX"), strings.HasPrefix(q, "CREATE INDEX"):
		f.ddls = append(f.ddls, q)
		return driver.RowsAffected(0), nil
	case strings.HasPrefix(q, "INSERT INTO analytics_schema"):
		f.version = int(args[0].Value.(int64))
		f.hasVer = true
		return driver.RowsAffected(1), nil
	case strings.HasPrefix(q, "INSERT INTO analytics_events"):
		install := args[6].Value.(string)
		seq := args[8].Value.(int64)
		props := args[12].Value.(string)
		if install != "" && seq > 0 {
			key := fmt.Sprintf("%s#%d", install, seq)
			if _, dup := f.seen[key]; dup {
				return driver.RowsAffected(0), nil
			}
			f.seen[key] = struct{}{}
		}
		f.events = append(f.events, fakeEvent{install: install, seq: seq, props: props})
		return driver.RowsAffected(1), nil
	default:
		return nil, errors.New("unexpected exec: " + q)
	}
}

func (f *fakePG) query(query string, args []driver.NamedValue) (driver.Rows, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	q := strings.TrimSpace(query)
	switch {
	case strings.HasPrefix(q, "SELECT version FROM analytics_schema"):
		if !f.hasVer {
			return &fakeRows{cols: []string{"version"}}, nil
		}
		return &fakeRows{cols: []string{"version"}, rows: [][]driver.Value{{int64(f.version)}}}, nil
	case strings.HasPrefix(q, "INSERT INTO analytics_profiles"):
		acct := args[0].Value.(string)
		first := args[1].Value.(time.Time)
		last := args[2].Value.(time.Time)
		rawProps := args[3].Value.(string)
		var incoming map[string]any
		_ = json.Unmarshal([]byte(rawProps), &incoming)
		p, ok := f.profiles[acct]
		if !ok {
			p = fakeProfile{first: first, last: last, props: make(map[string]any)}
		} else {
			if first.Before(p.first) {
				p.first = first
			}
			if last.After(p.last) {
				p.last = last
			}
		}
		maps.Copy(p.props, incoming)
		f.profiles[acct] = p
		encoded, _ := json.Marshal(p.props)
		return &fakeRows{
			cols: []string{"first_seen", "last_seen", "properties"},
			rows: [][]driver.Value{{p.first, p.last, encoded}},
		}, nil
	case strings.HasPrefix(q, "SELECT first_seen, last_seen, properties"):
		acct := args[0].Value.(string)
		p, ok := f.profiles[acct]
		if !ok {
			return &fakeRows{cols: []string{"first_seen", "last_seen", "properties"}}, nil
		}
		encoded, _ := json.Marshal(p.props)
		return &fakeRows{
			cols: []string{"first_seen", "last_seen", "properties"},
			rows: [][]driver.Value{{p.first, p.last, encoded}},
		}, nil
	default:
		return nil, errors.New("unexpected query: " + q)
	}
}

type fakeRows struct {
	cols []string
	rows [][]driver.Value
	idx  int
}

func (r *fakeRows) Columns() []string { return r.cols }
func (r *fakeRows) Close() error      { return nil }
func (r *fakeRows) Next(dest []driver.Value) error {
	if r.idx >= len(r.rows) {
		return io.EOF
	}
	copy(dest, r.rows[r.idx])
	r.idx++
	return nil
}
