package steam

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"sync"

	"github.com/nsgo-dev/nsgo-game/pkg/online/steamworks"
)

type statsExtDriver interface {
	GetStatInt(context.Context, string) (int64, error)
	GetStatFloat(context.Context, string) (float64, error)
	UpdateAvgRateStat(context.Context, string, float64, float64) error
	IndicateAchievementProgress(context.Context, string, uint32, uint32) error
}

type asyncDriver interface {
	StoreStatsAsync(done func(error)) (stop func())
	UploadScoreAsync(board string, score int64, keepBest bool, done func(error)) (stop func())
	QueryScoresAsync(board string, friends bool, limit int, done func([]Entry, error)) (stop func())
}

type clientDriver struct {
	client *steamworks.Client

	mu     sync.Mutex
	boards map[string]steamworks.LeaderboardHandle
}

// NewClientDriver returns a Driver backed by a shared *steamworks.Client.
// Because client owns Steamworks initialization, per-frame callback pumping and
// shutdown, the returned Driver's RunCallbacks and Shutdown are no-ops.
func NewClientDriver(client *steamworks.Client) Driver {
	if client == nil {
		return nil
	}
	return &clientDriver{
		client: client,
		boards: make(map[string]steamworks.LeaderboardHandle),
	}
}

func (d *clientDriver) Init(context.Context) (Player, error) {
	if d.client.Closed() {
		return Player{}, ErrClosed
	}
	id := d.client.SteamID()
	if id == 0 {
		return Player{}, nil
	}
	return Player{
		SteamID:     strconv.FormatUint(id, 10),
		PersonaName: d.client.PersonaName(),
	}, nil
}

func (d *clientDriver) SetAchievement(_ context.Context, id string) error {
	return d.client.SetAchievement(id)
}

func (d *clientDriver) SetStatInt(_ context.Context, id string, value int64) error {
	if value < math.MinInt32 || value > math.MaxInt32 {
		return fmt.Errorf("steam: stat %q value %d out of int32 range", id, value)
	}
	return d.client.Stats().SetInt(id, int32(value))
}

func (d *clientDriver) SetStatFloat(_ context.Context, id string, value float64) error {
	return d.client.Stats().SetFloat(id, float32(value))
}

func (d *clientDriver) GetStatInt(_ context.Context, id string) (int64, error) {
	v, err := d.client.Stats().GetInt(id)
	return int64(v), err
}

func (d *clientDriver) GetStatFloat(_ context.Context, id string) (float64, error) {
	v, err := d.client.Stats().GetFloat(id)
	return float64(v), err
}

func (d *clientDriver) UpdateAvgRateStat(_ context.Context, id string, countThisSession, sessionLength float64) error {
	return d.client.Stats().UpdateAvgRate(id, float32(countThisSession), sessionLength)
}

func (d *clientDriver) IndicateAchievementProgress(_ context.Context, id string, current, max uint32) error {
	return d.client.IndicateAchievementProgress(id, current, max)
}

func (d *clientDriver) StoreStats(ctx context.Context) error {
	return d.client.StoreStats(ctx)
}

func (d *clientDriver) StoreStatsAsync(done func(error)) func() {
	return d.client.StoreStatsAsync(done)
}

func (d *clientDriver) resolveBoard(ctx context.Context, name string) (steamworks.LeaderboardHandle, error) {
	d.mu.Lock()
	if h, ok := d.boards[name]; ok && h != 0 {
		d.mu.Unlock()
		return h, nil
	}
	d.mu.Unlock()
	h, err := d.client.FindOrCreateLeaderboard(ctx, name, steamworks.LeaderboardSortDescending, steamworks.LeaderboardDisplayNumeric)
	if err != nil {
		return 0, err
	}
	d.mu.Lock()
	d.boards[name] = h
	d.mu.Unlock()
	return h, nil
}

func (d *clientDriver) resolveBoardAsync(name string, done func(steamworks.LeaderboardHandle, error)) func() {
	d.mu.Lock()
	if h, ok := d.boards[name]; ok && h != 0 {
		d.mu.Unlock()
		done(h, nil)
		return func() {}
	}
	d.mu.Unlock()
	return d.client.FindOrCreateLeaderboardAsync(name, steamworks.LeaderboardSortDescending, steamworks.LeaderboardDisplayNumeric, func(h steamworks.LeaderboardHandle, err error) {
		if err == nil && h != 0 {
			d.mu.Lock()
			d.boards[name] = h
			d.mu.Unlock()
		}
		done(h, err)
	})
}

func (d *clientDriver) UploadScore(ctx context.Context, board string, score int64, keepBest bool) error {
	if score < math.MinInt32 || score > math.MaxInt32 {
		return fmt.Errorf("steam: score %d out of int32 range", score)
	}
	h, err := d.resolveBoard(ctx, board)
	if err != nil {
		return err
	}
	method := steamworks.LeaderboardUploadForceUpdate
	if keepBest {
		method = steamworks.LeaderboardUploadKeepBest
	}
	_, err = d.client.UploadLeaderboardScore(ctx, h, method, int32(score), nil)
	return err
}

func (d *clientDriver) UploadScoreAsync(board string, score int64, keepBest bool, done func(error)) func() {
	if score < math.MinInt32 || score > math.MaxInt32 {
		done(fmt.Errorf("steam: score %d out of int32 range", score))
		return func() {}
	}
	method := steamworks.LeaderboardUploadForceUpdate
	if keepBest {
		method = steamworks.LeaderboardUploadKeepBest
	}
	var (
		mu       sync.Mutex
		canceled bool
		active   func()
	)
	stop1 := d.resolveBoardAsync(board, func(h steamworks.LeaderboardHandle, err error) {
		mu.Lock()
		if canceled {
			mu.Unlock()
			return
		}
		mu.Unlock()
		if err != nil {
			done(err)
			return
		}
		stop2 := d.client.UploadLeaderboardScoreAsync(h, method, int32(score), nil, func(_ steamworks.LeaderboardUploadResult, upErr error) {
			done(upErr)
		})
		mu.Lock()
		if canceled {
			mu.Unlock()
			stop2()
			return
		}
		active = stop2
		mu.Unlock()
	})
	mu.Lock()
	if active == nil {
		active = stop1
	}
	mu.Unlock()
	return func() {
		mu.Lock()
		canceled = true
		fn := active
		active = nil
		mu.Unlock()
		if fn != nil {
			fn()
		}
	}
}

func toSteamEntries(raw []steamworks.LeaderboardEntry, limit int) []Entry {
	if limit > 0 && len(raw) > limit {
		raw = raw[:limit]
	}
	entries := make([]Entry, len(raw))
	for i, e := range raw {
		entries[i] = Entry{
			Rank:        int(e.GlobalRank),
			SteamID:     strconv.FormatUint(e.SteamID, 10),
			PersonaName: e.PersonaName,
			Score:       int64(e.Score),
		}
	}
	return entries
}

func (d *clientDriver) QueryScores(ctx context.Context, board string, friends bool, limit int) ([]Entry, error) {
	h, err := d.resolveBoard(ctx, board)
	if err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 25
	}
	req := steamworks.LeaderboardDataRequestGlobal
	if friends {
		req = steamworks.LeaderboardDataRequestFriends
	}
	raw, err := d.client.DownloadLeaderboardEntries(ctx, h, req, 1, int32(limit))
	if err != nil {
		return nil, err
	}
	return toSteamEntries(raw, limit), nil
}

func (d *clientDriver) QueryScoresAsync(board string, friends bool, limit int, done func([]Entry, error)) func() {
	if limit <= 0 {
		limit = 25
	}
	req := steamworks.LeaderboardDataRequestGlobal
	if friends {
		req = steamworks.LeaderboardDataRequestFriends
	}
	var (
		mu       sync.Mutex
		canceled bool
		active   func()
	)
	stop1 := d.resolveBoardAsync(board, func(h steamworks.LeaderboardHandle, err error) {
		mu.Lock()
		if canceled {
			mu.Unlock()
			return
		}
		mu.Unlock()
		if err != nil {
			done(nil, err)
			return
		}
		stop2 := d.client.DownloadLeaderboardEntriesAsync(h, req, 1, int32(limit), func(raw []steamworks.LeaderboardEntry, dlErr error) {
			if dlErr != nil {
				done(nil, dlErr)
				return
			}
			done(toSteamEntries(raw, limit), nil)
		})
		mu.Lock()
		if canceled {
			mu.Unlock()
			stop2()
			return
		}
		active = stop2
		mu.Unlock()
	})
	mu.Lock()
	if active == nil {
		active = stop1
	}
	mu.Unlock()
	return func() {
		mu.Lock()
		canceled = true
		fn := active
		active = nil
		mu.Unlock()
		if fn != nil {
			fn()
		}
	}
}

func (d *clientDriver) SetRichPresence(_ context.Context, key, value string) error {
	if d.client.Closed() {
		return ErrClosed
	}
	if !d.client.SetRichPresence(key, value) {
		return fmt.Errorf("steam: SetRichPresence(%q) rejected", key)
	}
	return nil
}

func (d *clientDriver) RunCallbacks()   {}
func (d *clientDriver) Shutdown() error { return nil }
