package achievements

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync"

	"github.com/nsgo-dev/nsgo-game/pkg/online/internal/ngio"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gameservices"
)

// NewgroundsConfig configures Newgrounds.io medal reporting for NewgroundsReporter.
type NewgroundsConfig struct {
	// AppID is the Newgrounds.io application identifier (for example "12345:AbCdEfGh").
	AppID string
	// SessionID is the signed-in Newgrounds session token. On js/wasm, an empty
	// SessionID is read from the page's ngio_session_id query parameter when present.
	SessionID string
	// EncryptionKey is the optional base64-encoded 16-byte AES-128 key from
	// Newgrounds Project Settings for encrypting Medal.unlock payloads.
	EncryptionKey string
	// Endpoint overrides the Newgrounds.io v3 gateway URL (useful in tests).
	Endpoint string
	// Debug enables Newgrounds.io debug mode on gateway calls.
	Debug bool
	// HTTPClient overrides the HTTP client used for gateway calls (useful in tests).
	HTTPClient *http.Client
}

type newgroundsReporter struct {
	cx     *core.Scope
	client *ngio.Client

	mu       sync.Mutex
	disposed bool
	baseCtx  context.Context
	cancel   context.CancelFunc
}

// NewgroundsReporter returns a Reporter that unlocks Newgrounds.io medals via
// Medal.unlock over the Newgrounds.io v3 gateway.
//
// Newgrounds medals do not track partial percentages, so reports with percent
// below 100 succeed locally without sending a network request; reaching 100
// sends Medal.unlock for the numeric medal ID declared under
// platforms.newgrounds. Answers arrive on cx's engine goroutine (or directly
// when cx is nil) and stop once cx is disposed.
func NewgroundsReporter(cx *core.Scope, cfg NewgroundsConfig) (Reporter, error) {
	client, err := ngio.NewClient(ngio.Config{
		AppID:         cfg.AppID,
		SessionID:     cfg.SessionID,
		EncryptionKey: cfg.EncryptionKey,
		Endpoint:      cfg.Endpoint,
		Debug:         cfg.Debug,
		HTTPClient:    cfg.HTTPClient,
	})
	if err != nil {
		return nil, fmt.Errorf("achievements: newgrounds: %w", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	r := &newgroundsReporter{
		cx:      cx,
		client:  client,
		baseCtx: ctx,
		cancel:  cancel,
	}
	if cx != nil {
		cx.Cleanup(r.dispose)
	}
	return r, nil
}

func (r *newgroundsReporter) dispose() {
	r.mu.Lock()
	r.disposed = true
	cancel := r.cancel
	r.cancel = nil
	r.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (r *newgroundsReporter) reply(done func(error), err error) {
	if done == nil {
		return
	}
	if r.cx == nil {
		done(err)
		return
	}
	r.cx.Post(func() {
		r.mu.Lock()
		disposed := r.disposed
		r.mu.Unlock()
		if disposed {
			return
		}
		done(err)
	})
}

func mapNewgroundsError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, ngio.ErrUnauthenticated) {
		return fmt.Errorf("%w: %w", gameservices.ErrUnauthenticated, err)
	}
	if errors.Is(err, ngio.ErrUnavailable) {
		return fmt.Errorf("%w: %w", gameservices.ErrUnavailable, err)
	}
	return err
}

func (r *newgroundsReporter) ReportAchievement(id string, percent float64, done func(error)) {
	r.mu.Lock()
	disposed := r.disposed
	ctx := r.baseCtx
	r.mu.Unlock()
	if disposed {
		return
	}
	medalID, err := ngio.ParseID(id)
	if err != nil {
		r.reply(done, fmt.Errorf("achievements: newgrounds medal ID: %w", err))
		return
	}
	if percent < 100 {
		// Newgrounds medals are unlock-only; acknowledge partial progress so Tracker
		// sends Medal.unlock once steps reach TotalSteps (100%).
		r.reply(done, nil)
		return
	}
	go func() {
		err := r.client.UnlockMedal(ctx, medalID)
		r.mu.Lock()
		stillDisposed := r.disposed
		r.mu.Unlock()
		if stillDisposed {
			return
		}
		r.reply(done, mapNewgroundsError(err))
	}()
}
