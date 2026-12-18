package leaderboard

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/nsgo-dev/nsgo-game/pkg/online/internal/ngio"
)

// NewgroundsConfig configures Newgrounds.io scoreboards for WithNewgrounds.
type NewgroundsConfig struct {
	// AppID is the Newgrounds.io application identifier (for example "12345:AbCdEfGh").
	AppID string
	// SessionID is the signed-in Newgrounds session token. On js/wasm, an empty
	// SessionID is read from the page's ngio_session_id query parameter when present.
	SessionID string
	// EncryptionKey is the optional base64-encoded 16-byte AES-128 key from
	// Newgrounds Project Settings for encrypting ScoreBoard calls.
	EncryptionKey string
	// Endpoint overrides the Newgrounds.io v3 gateway URL (useful in tests).
	Endpoint string
	// Debug enables Newgrounds.io debug mode on gateway calls.
	Debug bool
	// HTTPClient overrides the HTTP client used for gateway calls (useful in tests).
	HTTPClient *http.Client
}

// WithNewgrounds configures Service to use ProviderNewgrounds over the
// Newgrounds.io v3 gateway (App.checkSession, ScoreBoard.postScore, and
// ScoreBoard.getScores).
func WithNewgrounds(cfg NewgroundsConfig) Option {
	return func(sc *serviceConfig) {
		c := cfg
		sc.ngConfig = &c
		sc.ngNew = newNewgroundsClient
	}
}

// newgroundsClient is the part of ngio.Client the service calls. Service holds it as an interface, and only WithNewgrounds refers to ngio.NewClient, so a game that never calls WithNewgrounds does not link net/http and crypto/tls into its binary.
type newgroundsClient interface {
	CheckSession(ctx context.Context) (ngio.User, error)
	PostScore(ctx context.Context, boardID int, value int64) error
	GetScores(ctx context.Context, boardID int, period string, limit int, social bool) ([]ngio.Score, error)
}

func newNewgroundsClient(cfg NewgroundsConfig) (newgroundsClient, error) {
	c, err := ngio.NewClient(ngio.Config{
		AppID:         cfg.AppID,
		SessionID:     cfg.SessionID,
		EncryptionKey: cfg.EncryptionKey,
		Endpoint:      cfg.Endpoint,
		Debug:         cfg.Debug,
		HTTPClient:    cfg.HTTPClient,
	})
	if err != nil {
		return nil, err
	}
	return c, nil
}

func (s *Service) disposeNewgrounds() {
	s.ngMu.Lock()
	s.ngDisposed = true
	cancel := s.ngCancel
	s.ngCancel = nil
	s.ngMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (s *Service) isNewgroundsDisposed() bool {
	s.ngMu.Lock()
	disposed := s.ngDisposed
	s.ngMu.Unlock()
	return disposed
}

func mapNewgroundsError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, ngio.ErrUnauthenticated) {
		return fmt.Errorf("%w: %w", ErrUnauthenticated, err)
	}
	if errors.Is(err, ngio.ErrUnavailable) {
		return fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	return err
}

func (s *Service) signInNewgrounds(done func(Player, error)) {
	if s.ngClient == nil {
		s.post(func() {
			if done != nil {
				done(Player{}, ErrUnsupported)
			}
		})
		return
	}
	ctx := s.ngCtx
	go func() {
		user, err := s.ngClient.CheckSession(ctx)
		if s.isNewgroundsDisposed() {
			return
		}
		mappedErr := mapNewgroundsError(err)
		s.post(func() {
			if s.isNewgroundsDisposed() {
				return
			}
			if mappedErr != nil {
				s.noteSignedOut(mappedErr)
				if done != nil {
					done(Player{}, mappedErr)
				}
				return
			}
			p := Player{
				ID:            strconv.FormatInt(user.ID, 10),
				DisplayName:   user.Name,
				Authenticated: true,
			}
			s.player.Set(p)
			if done != nil {
				done(p, nil)
			}
		})
	}()
}

func (s *Service) submitNewgrounds(b Board, score int64, done func(error)) {
	if s.ngClient == nil {
		s.fail(ErrUnsupported, done)
		return
	}
	boardID, err := ngio.ParseID(b.Newgrounds)
	if err != nil {
		s.fail(fmt.Errorf("leaderboard: newgrounds board ID: %w", err), done)
		return
	}
	ctx := s.ngCtx
	go func() {
		postErr := s.ngClient.PostScore(ctx, boardID, score)
		if s.isNewgroundsDisposed() {
			return
		}
		mappedErr := mapNewgroundsError(postErr)
		s.post(func() {
			if s.isNewgroundsDisposed() {
				return
			}
			s.noteSignedOut(mappedErr)
			if done != nil {
				done(mappedErr)
			}
		})
	}()
}

func newgroundsPeriod(scope TimeScope) string {
	switch scope {
	case Today:
		return "D"
	case Week:
		return "W"
	default:
		return "A"
	}
}

func (s *Service) scoresNewgrounds(b Board, q Query, done func([]Entry, error)) {
	if s.ngClient == nil {
		s.post(func() { done(nil, ErrUnsupported) })
		return
	}
	boardID, err := ngio.ParseID(b.Newgrounds)
	if err != nil {
		s.post(func() { done(nil, fmt.Errorf("leaderboard: newgrounds board ID: %w", err)) })
		return
	}
	limit := q.Limit
	if limit <= 0 {
		limit = 25
	}
	if limit > 100 {
		limit = 100
	}
	period := newgroundsPeriod(q.Time)
	social := q.Players == Friends
	boardIDStr := b.Newgrounds
	ctx := s.ngCtx
	go func() {
		raw, getErr := s.ngClient.GetScores(ctx, boardID, period, limit, social)
		if s.isNewgroundsDisposed() {
			return
		}
		mappedErr := mapNewgroundsError(getErr)
		if mappedErr != nil {
			s.post(func() {
				if s.isNewgroundsDisposed() {
					return
				}
				s.noteSignedOut(mappedErr)
				done(nil, mappedErr)
			})
			return
		}
		if len(raw) > limit {
			raw = raw[:limit]
		}
		entries := make([]Entry, len(raw))
		for i, r := range raw {
			entries[i] = Entry{
				LeaderboardID: boardIDStr,
				PlayerID:      strconv.FormatInt(r.User.ID, 10),
				DisplayName:   r.User.Name,
				Score:         r.Value,
				Rank:          i + 1,
			}
		}
		s.post(func() {
			if s.isNewgroundsDisposed() {
				return
			}
			done(entries, nil)
		})
	}()
}
