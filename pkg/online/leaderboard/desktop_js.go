//go:build js && wasm

package leaderboard

import (
	"github.com/nsgo-dev/nsgo-game/pkg/online/eos"
	"github.com/nsgo-dev/nsgo-game/pkg/online/steamworks"
	"github.com/nsgo-dev/nsgo/core"
)

// Steamworks and Epic Online Services are desktop-only SDKs; stubbing them on
// js/wasm keeps their client methods and decoding helpers out of web binaries.

func currentSteamClient() *steamworks.Client { return nil }
func currentEOSPlatform() *eos.Platform      { return nil }

func desktopProviderFor(_ core.OS, _ *steamworks.Client, _ *eos.Platform, _ bool) Provider {
	return ProviderNone
}

func (s *Service) steamClient() *steamworks.Client { return nil }
func (s *Service) eosPlatform() *eos.Platform      { return nil }
func (s *Service) steamAvailable() bool            { return false }
func (s *Service) epicAvailable() bool             { return false }
func (s *Service) disposeSteam()                   {}

func (s *Service) signInSteam(done func(Player, error)) {
	s.post(func() {
		if done != nil {
			done(Player{}, ErrUnsupported)
		}
	})
}

func (s *Service) showSteam() error { return ErrUnsupported }

func (s *Service) submitSteam(_ Board, _ int64, _ []int32, done func(error)) {
	s.fail(ErrUnsupported, done)
}

func (s *Service) scoresSteam(_ Board, _ Query, done func([]Entry, error)) {
	if done == nil {
		return
	}
	s.post(func() { done(nil, ErrUnsupported) })
}

func (s *Service) signInEpic(done func(Player, error)) {
	s.post(func() {
		if done != nil {
			done(Player{}, ErrUnsupported)
		}
	})
}

func (s *Service) submitEpic(_ Board, _ int64, done func(error)) {
	s.fail(ErrUnsupported, done)
}

func (s *Service) scoresEpic(_ Board, _ Query, done func([]Entry, error)) {
	if done == nil {
		return
	}
	s.post(func() { done(nil, ErrUnsupported) })
}
