package leaderboard

import (
	"context"
	"errors"
	"fmt"

	selfhostclient "github.com/nsgo-dev/nsgo-game/pkg/online/leaderboard/selfhost/client"
)

// selfHostClient is the part of selfhost/client.Client the service calls. Service holds it as an interface, and only WithSelfHost converts *selfhostclient.Client to it, so a game that never calls WithSelfHost does not link selfhost/client, net/http, or crypto/tls into its binary.
type selfHostClient interface {
	Boards(ctx context.Context) ([]selfhostclient.Board, error)
	Submit(ctx context.Context, board string, sub selfhostclient.Submission) (selfhostclient.SubmitResult, error)
	Top(ctx context.Context, board string, opts selfhostclient.TopOptions) (selfhostclient.Page, error)
}

// WithSelfHost configures Service to talk to a self-hosted leaderboard service through client (selecting ProviderSelfHost). Boards in the catalog use their selfHost entry as the remote board name. Passing nil leaves the platform provider unchanged.
func WithSelfHost(c *selfhostclient.Client) Option {
	return func(cfg *serviceConfig) {
		if c == nil {
			cfg.selfHost = nil
			return
		}
		cfg.selfHost = c
	}
}

func (s *Service) signInSelfHost(done func(Player, error)) {
	ctx := s.cx.Context()
	go func() {
		_, err := s.selfHost.Boards(ctx)
		s.post(func() {
			if err != nil {
				mapped := mapSelfHostError(err)
				if errors.Is(mapped, ErrUnauthenticated) {
					s.player.Set(Player{})
				}
				if done != nil {
					done(Player{}, mapped)
				}
				return
			}
			p := Player{ID: s.player.Get().ID, Authenticated: true}
			s.player.Set(p)
			if done != nil {
				done(p, nil)
			}
		})
	}()
}

func (s *Service) submitSelfHost(boardID string, score int64, done func(error)) {
	ctx := s.cx.Context()
	go func() {
		res, err := s.selfHost.Submit(ctx, boardID, selfhostclient.Submission{Score: score})
		s.post(func() {
			if err != nil {
				mapped := mapSelfHostError(err)
				s.noteSignedOut(mapped)
				if done != nil {
					done(mapped)
				}
				return
			}
			if res.Entry.Account != "" {
				cur := s.player.Get()
				if !cur.Authenticated || cur.ID != res.Entry.Account {
					s.player.Set(Player{ID: res.Entry.Account, Authenticated: true})
				}
			}
			if done != nil {
				done(nil)
			}
		})
	}()
}

func (s *Service) scoresSelfHost(boardID string, q Query, done func([]Entry, error)) {
	// The time window of a self-hosted board (all-time, daily or weekly) is fixed by the server's board configuration, so only the default AllTime scope maps onto it: Scores returns the board's current period. Week and Today cannot be honoured and fail instead of silently returning a different window.
	if q.Players == Friends || q.Time != AllTime {
		s.post(func() { done(nil, ErrUnsupported) })
		return
	}
	limit := q.Limit
	if limit <= 0 {
		limit = 25
	} else if limit > 100 {
		limit = 100
	}
	ctx := s.cx.Context()
	go func() {
		page, err := s.selfHost.Top(ctx, boardID, selfhostclient.TopOptions{Limit: limit})
		s.post(func() {
			if err != nil {
				mapped := mapSelfHostError(err)
				s.noteSignedOut(mapped)
				done(nil, mapped)
				return
			}
			entries := make([]Entry, 0, len(page.Entries))
			for _, e := range page.Entries {
				entries = append(entries, Entry{
					LeaderboardID: boardID,
					PlayerID:      e.Account,
					Score:         e.Score,
					Rank:          e.Rank,
				})
			}
			done(entries, nil)
		})
	}()
}

func mapSelfHostError(err error) error {
	if errors.Is(err, selfhostclient.ErrInvalidToken) {
		return fmt.Errorf("%w: %w", ErrUnauthenticated, err)
	}
	return fmt.Errorf("%w: %w", ErrUnavailable, err)
}
