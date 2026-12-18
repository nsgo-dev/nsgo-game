//go:build !js || !wasm

package leaderboard

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"

	"github.com/nsgo-dev/nsgo-game/pkg/online/eos"
	"github.com/nsgo-dev/nsgo-game/pkg/online/steamworks"
	"github.com/nsgo-dev/nsgo/core"
)

func currentSteamClient() *steamworks.Client { return steamworks.Current() }
func currentEOSPlatform() *eos.Platform      { return eos.Current() }

func desktopProviderFor(os core.OS, steamClient *steamworks.Client, eosPlatform *eos.Platform, preferEpic bool) Provider {
	switch os {
	case core.OSMacOS, core.OSWindows, core.OSLinux:
		if preferEpic && eosPlatform != nil && !eosPlatform.Closed() {
			return ProviderEpic
		}
		if steamClient != nil && !steamClient.Closed() {
			return ProviderSteam
		}
		if eosPlatform != nil && !eosPlatform.Closed() {
			return ProviderEpic
		}
	}
	return ProviderNone
}

func (s *Service) steamAvailable() bool {
	c := s.steamClient()
	return c != nil && !c.Closed()
}

func (s *Service) epicAvailable() bool {
	p := s.eosPlatform()
	return p != nil && !p.Closed()
}

func (s *Service) steamClient() *steamworks.Client {
	if s.steamClientOpt != nil {
		return s.steamClientOpt
	}
	return steamworks.Current()
}

func (s *Service) disposeSteam() {
	s.steamMu.Lock()
	s.steamDisposed = true
	stops := make([]func(), 0, len(s.steamStops))
	for _, fn := range s.steamStops {
		stops = append(stops, fn)
	}
	clear(s.steamStops)
	clear(s.steamFinding)
	s.steamMu.Unlock()
	for _, fn := range stops {
		fn()
	}
}

func (s *Service) runTrackedSteamCall(start func(release func()) func()) {
	var (
		stopID   uint64
		finished bool
	)
	release := func() {
		s.steamMu.Lock()
		finished = true
		if stopID != 0 {
			delete(s.steamStops, stopID)
			stopID = 0
		}
		s.steamMu.Unlock()
	}
	stop := start(release)
	if stop == nil {
		return
	}
	s.steamMu.Lock()
	if finished {
		s.steamMu.Unlock()
		return
	}
	if s.steamDisposed {
		s.steamMu.Unlock()
		stop()
		return
	}
	s.steamNextStop++
	stopID = s.steamNextStop
	s.steamStops[stopID] = stop
	s.steamMu.Unlock()
}

func (s *Service) signInSteam(done func(Player, error)) {
	c := s.steamClient()
	if c == nil || c.Closed() {
		s.post(func() {
			if done != nil {
				done(Player{}, ErrUnsupported)
			}
		})
		return
	}
	steamID := c.SteamID()
	name := c.PersonaName()
	s.post(func() {
		if steamID == 0 {
			s.player.Set(Player{})
			if done != nil {
				done(Player{}, ErrUnauthenticated)
			}
			return
		}
		p := Player{
			ID:            strconv.FormatUint(steamID, 10),
			DisplayName:   name,
			Authenticated: true,
		}
		s.player.Set(p)
		if done != nil {
			done(p, nil)
		}
	})
}

func (s *Service) showSteam() error {
	c := s.steamClient()
	if c == nil || c.Closed() {
		return ErrUnsupported
	}
	if !c.OpenOverlay("stats") {
		return ErrUnavailable
	}
	return nil
}

func steamSortMethod(order Order) steamworks.LeaderboardSort {
	if order == OrderAsc {
		return steamworks.LeaderboardSortAscending
	}
	return steamworks.LeaderboardSortDescending
}

func steamDisplayType(display SteamDisplayType) steamworks.LeaderboardDisplay {
	switch display {
	case SteamDisplaySeconds:
		return steamworks.LeaderboardDisplayTimeSeconds
	case SteamDisplayMilliseconds:
		return steamworks.LeaderboardDisplayTimeMilliSeconds
	default:
		return steamworks.LeaderboardDisplayNumeric
	}
}

func steamUploadMethod(method SteamUploadMethod) steamworks.LeaderboardUploadMethod {
	if method == SteamUploadForceUpdate {
		return steamworks.LeaderboardUploadForceUpdate
	}
	return steamworks.LeaderboardUploadKeepBest
}

func mapSteamError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, steamworks.ErrUnavailable) || errors.Is(err, steamworks.ErrClosed) {
		return fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	return err
}

func (s *Service) findOrCreateSteamBoard(c *steamworks.Client, b Board, fn func(steamworks.LeaderboardHandle, error)) {
	boardName := b.Steam.Name
	s.steamMu.Lock()
	if s.steamDisposed {
		s.steamMu.Unlock()
		return
	}
	if s.steamClientRef != c {
		s.steamClientRef = c
		clear(s.steamHandles)
		clear(s.steamFinding)
	}
	if h, ok := s.steamHandles[boardName]; ok && h != 0 {
		s.steamMu.Unlock()
		fn(h, nil)
		return
	}
	if waiters, inFlight := s.steamFinding[boardName]; inFlight {
		s.steamFinding[boardName] = append(waiters, fn)
		s.steamMu.Unlock()
		return
	}
	s.steamFinding[boardName] = []func(steamworks.LeaderboardHandle, error){fn}
	s.steamMu.Unlock()

	s.runTrackedSteamCall(func(release func()) func() {
		return c.FindOrCreateLeaderboardAsync(
			boardName,
			steamSortMethod(b.Steam.EffectiveSort()),
			steamDisplayType(b.Steam.EffectiveDisplay()),
			func(h steamworks.LeaderboardHandle, err error) {
				release()
				s.steamMu.Lock()
				if s.steamDisposed {
					s.steamMu.Unlock()
					return
				}
				waiters := s.steamFinding[boardName]
				delete(s.steamFinding, boardName)
				if err == nil && h != 0 && s.steamClientRef == c {
					s.steamHandles[boardName] = h
				}
				s.steamMu.Unlock()

				mappedErr := mapSteamError(err)
				for _, w := range waiters {
					w(h, mappedErr)
				}
			},
		)
	})
}

func (s *Service) submitSteam(b Board, score int64, details []int32, done func(error)) {
	c := s.steamClient()
	if c == nil || c.Closed() {
		s.fail(ErrUnsupported, done)
		return
	}
	if score < math.MinInt32 || score > math.MaxInt32 {
		s.fail(fmt.Errorf("leaderboard: Steam score %d is out of int32 range", score), done)
		return
	}
	if len(details) > steamworks.MaxLeaderboardDetails {
		s.fail(fmt.Errorf("leaderboard: %d Steam score details exceed limit %d", len(details), steamworks.MaxLeaderboardDetails), done)
		return
	}
	detailsCopy := slices.Clone(details)
	uploadMethod := steamUploadMethod(b.Steam.EffectiveUpload())

	s.findOrCreateSteamBoard(c, b, func(handle steamworks.LeaderboardHandle, err error) {
		if err != nil {
			s.fail(err, done)
			return
		}
		s.runTrackedSteamCall(func(release func()) func() {
			return c.UploadLeaderboardScoreAsync(handle, uploadMethod, int32(score), detailsCopy, func(_ steamworks.LeaderboardUploadResult, upErr error) {
				release()
				s.post(func() {
					if done != nil {
						done(mapSteamError(upErr))
					}
				})
			})
		})
	})
}

func (s *Service) scoresSteam(b Board, q Query, done func([]Entry, error)) {
	c := s.steamClient()
	if c == nil || c.Closed() {
		s.post(func() { done(nil, ErrUnsupported) })
		return
	}
	limit := q.Limit
	if limit <= 0 {
		limit = 25
	}
	if limit > 100 {
		limit = 100
	}

	var (
		req        steamworks.LeaderboardDataRequest
		rangeStart int32
		rangeEnd   int32
	)
	switch {
	case q.Players == Friends:
		req = steamworks.LeaderboardDataRequestFriends
		rangeStart = 1
		rangeEnd = int32(limit)
	case q.AroundPlayer:
		req = steamworks.LeaderboardDataRequestGlobalAroundUser
		before := (limit - 1) / 2
		after := limit - 1 - before
		rangeStart = int32(-before)
		rangeEnd = int32(after)
	default:
		req = steamworks.LeaderboardDataRequestGlobal
		rangeStart = 1
		rangeEnd = int32(limit)
	}

	boardName := b.Steam.Name
	s.findOrCreateSteamBoard(c, b, func(handle steamworks.LeaderboardHandle, err error) {
		if err != nil {
			s.post(func() { done(nil, err) })
			return
		}
		s.runTrackedSteamCall(func(release func()) func() {
			return c.DownloadLeaderboardEntriesAsync(handle, req, rangeStart, rangeEnd, func(raw []steamworks.LeaderboardEntry, dlErr error) {
				release()
				if dlErr != nil {
					s.post(func() { done(nil, mapSteamError(dlErr)) })
					return
				}
				if len(raw) > limit {
					raw = raw[:limit]
				}
				entries := make([]Entry, len(raw))
				for i, e := range raw {
					entries[i] = Entry{
						LeaderboardID: boardName,
						PlayerID:      strconv.FormatUint(e.SteamID, 10),
						DisplayName:   e.PersonaName,
						Score:         int64(e.Score),
						Rank:          int(e.GlobalRank),
					}
				}
				s.post(func() { done(entries, nil) })
			})
		})
	})
}
