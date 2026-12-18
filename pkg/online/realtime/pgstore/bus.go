package pgstore

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"

	"github.com/nsgo-dev/nsgo-game/pkg/online/realtime"
)

// DefaultChannel is the PostgreSQL LISTEN/NOTIFY channel name used by OpenBus
// when channel is empty.
const DefaultChannel = "nsgo_realtime_events"

// MaxNotifyBytes is the maximum serialized JSON payload size allowed for a
// single PostgreSQL NOTIFY call (leaving headroom below PostgreSQL's 8000-byte limit).
const MaxNotifyBytes = 7900

// ValidateChannel checks that channel is a safe unquoted PostgreSQL identifier
// ([A-Za-z_][A-Za-z0-9_]{0,62}).
func ValidateChannel(channel string) error {
	if channel == "" || len(channel) > 63 {
		return fmt.Errorf("pgstore: invalid channel %q", channel)
	}
	for i := 0; i < len(channel); i++ {
		c := channel[i]
		isLetter := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_'
		isDigit := c >= '0' && c <= '9'
		if i == 0 && !isLetter {
			return fmt.Errorf("pgstore: invalid channel %q", channel)
		}
		if !isLetter && !isDigit {
			return fmt.Errorf("pgstore: invalid channel %q", channel)
		}
	}
	return nil
}

// Bus implements realtime.Bus over PostgreSQL LISTEN/NOTIFY using pgx.
// Several realtime service processes sharing the same database and channel
// receive each other's notifications, status changes, and session kicks.
type Bus struct {
	cfg     *pgx.ConnConfig
	channel string
	pubDB   *sql.DB

	mu        sync.RWMutex
	closed    bool
	nextSubID uint64
	subs      map[uint64]func(realtime.BusEvent)

	cancel context.CancelFunc
	wg     sync.WaitGroup
}

var _ realtime.Bus = (*Bus)(nil)

// OpenBus connects to the Postgres database named by dsn, starts listening on
// channel (DefaultChannel when empty), and returns a ready realtime.Bus.
// LISTEN completes before OpenBus returns. Call Close when the process stops.
func OpenBus(ctx context.Context, dsn string, channel string) (*Bus, error) {
	if channel == "" {
		channel = DefaultChannel
	}
	if err := ValidateChannel(channel); err != nil {
		return nil, err
	}
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		return nil, errors.New("pgstore: cannot parse the Postgres DSN")
	}

	pubDB := stdlib.OpenDB(*cfg)
	if err := pubDB.PingContext(ctx); err != nil {
		_ = pubDB.Close()
		return nil, fmt.Errorf("pgstore: connect publisher: %w", err)
	}

	listenConn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		_ = pubDB.Close()
		return nil, fmt.Errorf("pgstore: connect listener: %w", err)
	}
	if _, err := listenConn.Exec(ctx, "LISTEN "+channel); err != nil {
		_ = listenConn.Close(context.Background())
		_ = pubDB.Close()
		return nil, fmt.Errorf("pgstore: listen %s: %w", channel, err)
	}

	loopCtx, cancel := context.WithCancel(context.Background())
	b := &Bus{
		cfg:     cfg,
		channel: channel,
		pubDB:   pubDB,
		subs:    make(map[uint64]func(realtime.BusEvent)),
		cancel:  cancel,
	}
	b.wg.Add(1)
	go b.listenLoop(loopCtx, listenConn)
	return b, nil
}

// Channel returns the PostgreSQL LISTEN/NOTIFY channel name used by b.
func (b *Bus) Channel() string { return b.channel }

// Publish encodes event as JSON and sends it via PostgreSQL pg_notify.
func (b *Bus) Publish(ctx context.Context, event realtime.BusEvent) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	b.mu.RLock()
	closed := b.closed
	b.mu.RUnlock()
	if closed {
		return realtime.ErrClosed
	}
	payload, err := json.Marshal(event)
	if err != nil {
		return fmt.Errorf("pgstore: marshal bus event: %w", err)
	}
	if len(payload) > MaxNotifyBytes {
		return fmt.Errorf("%w: bus payload %d bytes exceeds %d", realtime.ErrPayloadTooLarge, len(payload), MaxNotifyBytes)
	}
	if _, err := b.pubDB.ExecContext(ctx, `SELECT pg_notify($1, $2)`, b.channel, string(payload)); err != nil {
		return fmt.Errorf("pgstore: notify: %w", err)
	}
	return nil
}

// Subscribe registers fn to receive decoded BusEvents arriving on the channel.
func (b *Bus) Subscribe(ctx context.Context, fn func(realtime.BusEvent)) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if fn == nil {
		return nil, errors.New("pgstore: nil bus subscriber")
	}
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return nil, realtime.ErrClosed
	}
	b.nextSubID++
	id := b.nextSubID
	b.subs[id] = fn
	b.mu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			b.mu.Lock()
			delete(b.subs, id)
			b.mu.Unlock()
		})
	}, nil
}

// Close stops the listener goroutine and closes all Postgres connections.
func (b *Bus) Close() error {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return nil
	}
	b.closed = true
	clear(b.subs)
	b.mu.Unlock()

	b.cancel()
	b.wg.Wait()
	return b.pubDB.Close()
}

func (b *Bus) listenLoop(ctx context.Context, conn *pgx.Conn) {
	defer b.wg.Done()
	defer func() {
		if conn != nil {
			_ = conn.Close(context.Background())
		}
	}()
	const initialBackoff = 100 * time.Millisecond
	const maxBackoff = 5 * time.Second
	backoff := initialBackoff
	connectedAt := time.Now()

	sleepBackoff := func() bool {
		timer := time.NewTimer(backoff)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return false
		case <-timer.C:
			backoff = min(backoff*2, maxBackoff)
			return true
		}
	}

	for {
		if conn == nil {
			if ctx.Err() != nil {
				return
			}
			var err error
			conn, err = pgx.ConnectConfig(ctx, b.cfg)
			if err == nil {
				if _, execErr := conn.Exec(ctx, "LISTEN "+b.channel); execErr != nil {
					_ = conn.Close(context.Background())
					conn = nil
					err = execErr
				}
			}
			if err != nil {
				if !sleepBackoff() {
					return
				}
				continue
			}
			connectedAt = time.Now()
		}

		notif, err := conn.WaitForNotification(ctx)
		if err != nil {
			_ = conn.Close(context.Background())
			conn = nil
			if ctx.Err() != nil {
				return
			}
			if time.Since(connectedAt) >= maxBackoff {
				backoff = initialBackoff
			}
			if !sleepBackoff() {
				return
			}
			continue
		}
		backoff = initialBackoff

		var ev realtime.BusEvent
		if err := json.Unmarshal([]byte(notif.Payload), &ev); err != nil {
			continue
		}
		b.dispatch(ev)
	}
}

func (b *Bus) dispatch(ev realtime.BusEvent) {
	b.mu.RLock()
	if b.closed {
		b.mu.RUnlock()
		return
	}
	fns := make([]func(realtime.BusEvent), 0, len(b.subs))
	for _, fn := range b.subs {
		fns = append(fns, fn)
	}
	b.mu.RUnlock()

	for _, fn := range fns {
		fn(cloneBusEvent(ev))
	}
}

func cloneBusEvent(ev realtime.BusEvent) realtime.BusEvent {
	if ev.Notification != nil {
		cp := realtime.CloneNotification(*ev.Notification)
		ev.Notification = &cp
	}
	if ev.Status != nil {
		cp := *ev.Status
		ev.Status = &cp
	}
	if ev.Payload != nil {
		ev.Payload = slices.Clone(ev.Payload)
	}
	return ev
}
