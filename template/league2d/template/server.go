//go:build !js

package main

import (
	"context"
	"crypto/ed25519"
	_ "embed"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"

	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts"
	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/authtoken"
	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/sqlitestore"
	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/sqlstore"
	"github.com/nsgo-dev/nsgo-game/pkg/online/backend"
	"github.com/nsgo-dev/nsgo-game/pkg/online/leaderboard/selfhost"
)

// accountsYAML is the account service's configuration (accounts.ParseConfig): guests on, tokens for the leaderboard's audience, and the web origins that may call it.
//
//go:embed server/accounts.yaml
var accountsYAML []byte

// leaderboardYAML is the leaderboard service's configuration (selfhost.ParseConfig): the all-time global board and the weekly board, which keeps one earlier week readable.
//
//go:embed server/leaderboard.yaml
var leaderboardYAML []byte

// The files the server keeps in its data directory.
const (
	keyFile      = "key.pem"
	accountsFile = "accounts.db"
	scoresDir    = "scores"
)

// leagueServer is the game's server: the account service under /accounts/ and the leaderboard service under /leaderboard/ of one handler, with everything they keep in one data directory, so a restart on the same directory keeps every guest's session and rank.
type leagueServer struct {
	handler  http.Handler
	accounts *sqlstore.Store
	scores   *selfhost.FileStore
}

// openServer opens the server on the data directory dir, creating it and the signing key on the first start.
func openServer(ctx context.Context, dir string) (_ *leagueServer, err error) {
	accountsCfg, err := accounts.ParseConfig(accountsYAML)
	if err != nil {
		return nil, fmt.Errorf("server/accounts.yaml: %w", err)
	}
	boardsCfg, err := selfhost.ParseConfig(leaderboardYAML)
	if err != nil {
		return nil, fmt.Errorf("server/leaderboard.yaml: %w", err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	key, err := loadOrCreateKey(filepath.Join(dir, keyFile))
	if err != nil {
		return nil, err
	}
	s := &leagueServer{}
	defer func() {
		if err != nil {
			_ = s.Close()
		}
	}()
	if s.accounts, err = sqlitestore.Open(ctx, filepath.Join(dir, accountsFile)); err != nil {
		return nil, err
	}
	accountService, err := accounts.New(accountsCfg, accounts.Options{Store: s.accounts, Key: key})
	if err != nil {
		return nil, err
	}
	// The leaderboard verifies the account service's tokens offline, accepting only those issued for its own audience, so a token a player sends a game server cannot post scores.
	tokens, err := authtoken.NewVerifierFor(accountService.KeySet(), boardsCfg.TokenAudience())
	if err != nil {
		return nil, err
	}
	if s.scores, err = selfhost.OpenFileStore(filepath.Join(dir, scoresDir), selfhost.FileStoreOptions{Sync: true}); err != nil {
		return nil, err
	}
	boards, err := selfhost.New(ctx, boardsCfg, selfhost.Options{Store: s.scores, Tokens: tokens})
	if err != nil {
		return nil, err
	}
	// The game defines no RPCs of its own, so the backend only routes to the two services, which check their own tokens and answer their own CORS requests.
	b := backend.New(func(*http.Request) (backend.Caller, error) {
		return backend.Caller{}, errors.New("league: the server has no RPCs")
	})
	if err := b.Mount("/accounts/", accountService.Handler()); err != nil {
		return nil, err
	}
	if err := b.Mount("/leaderboard/", boards.Handler()); err != nil {
		return nil, err
	}
	s.handler = b
	return s, nil
}

// Handler serves both services.
func (s *leagueServer) Handler() http.Handler { return s.handler }

// Close closes the account database and the score files.
func (s *leagueServer) Close() error {
	var errs []error
	if s.accounts != nil {
		errs = append(errs, s.accounts.Close())
	}
	if s.scores != nil {
		errs = append(errs, s.scores.Close())
	}
	return errors.Join(errs...)
}

// loadOrCreateKey reads the token signing key at path, or generates one and writes it there, readable by its owner only, when there is none yet.
func loadOrCreateKey(path string) (ed25519.PrivateKey, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		key, err := authtoken.GenerateKey(nil)
		if err != nil {
			return nil, err
		}
		if data, err = authtoken.MarshalPrivateKey(key); err != nil {
			return nil, err
		}
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return nil, err
		}
		if _, err := f.Write(data); err != nil {
			_ = f.Close()
			_ = os.Remove(path)
			return nil, err
		}
		if err := f.Close(); err != nil {
			_ = os.Remove(path)
			return nil, err
		}
		return key, nil
	}
	if err != nil {
		return nil, err
	}
	key, err := authtoken.ParsePrivateKey(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return key, nil
}
