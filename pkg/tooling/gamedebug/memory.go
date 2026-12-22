//go:build !release

package gamedebug

import (
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
)

var _ sprite.MemoryReporter = (*MemoryTracker)(nil)

type trackedAsset struct {
	kind  AssetKind
	bytes int64
}

// MemoryTracker accounts for decoded asset memory grouped by owner (such as level or scene) and validates per-group and total byte budgets.
type MemoryTracker struct {
	mu          sync.Mutex
	groups      map[string]map[string]trackedAsset
	budgets     map[string]int64
	totalBudget int64
	totalBytes  int64
	// OnBudget is called once when a Track operation crosses a group or total budget.
	OnBudget  func(GroupMemory)
	groupOver map[string]bool
	totalOver bool
}

// NewMemoryTracker returns an empty asset MemoryTracker.
func NewMemoryTracker() *MemoryTracker {
	return &MemoryTracker{
		groups:    make(map[string]map[string]trackedAsset),
		budgets:   make(map[string]int64),
		groupOver: make(map[string]bool),
	}
}

// Track records or updates an asset named name in group with its AssetKind and size in bytes. Negative byte counts are clamped to 0.
func (m *MemoryTracker) Track(group, name string, kind AssetKind, bytes int64) {
	if m == nil || group == "" || name == "" {
		return
	}
	if bytes < 0 {
		bytes = 0
	}
	m.mu.Lock()
	assets := m.groups[group]
	if assets == nil {
		assets = make(map[string]trackedAsset)
		m.groups[group] = assets
	}
	if prev, ok := assets[name]; ok {
		m.totalBytes -= prev.bytes
	}
	assets[name] = trackedAsset{kind: kind, bytes: bytes}
	m.totalBytes += bytes
	snapshot := m.groupMemoryLocked(group)
	crossed := snapshot.Budget > 0 && snapshot.TotalBytes > snapshot.Budget && !m.groupOver[snapshot.Group]
	if snapshot.Budget > 0 && snapshot.TotalBytes <= snapshot.Budget {
		m.groupOver[snapshot.Group] = false
	}
	if crossed {
		m.groupOver[snapshot.Group] = true
	}
	totalCrossed := m.totalBudget > 0 && m.totalBytes > m.totalBudget && !m.totalOver
	if m.totalBudget > 0 && m.totalBytes <= m.totalBudget {
		m.totalOver = false
	}
	if totalCrossed {
		m.totalOver = true
	}
	totalSnapshot := GroupMemory{Group: "", TotalBytes: m.totalBytes, Budget: m.totalBudget, OverBudget: m.totalBudget > 0 && m.totalBytes > m.totalBudget}
	callback := m.OnBudget
	m.mu.Unlock()
	if callback != nil {
		if crossed {
			callback(snapshot)
		}
		if totalCrossed {
			callback(totalSnapshot)
		}
	}
}

func (m *MemoryTracker) groupMemoryLocked(name string) GroupMemory {
	assets := m.groups[name]
	var total int64
	byKind := make(map[AssetKind]int64, len(assets))
	for _, a := range assets {
		total += a.bytes
		byKind[a.kind] += a.bytes
	}
	b := m.budgets[name]
	return GroupMemory{Group: name, TotalBytes: total, Budget: b, OverBudget: b > 0 && total > b, Count: len(assets), ByKind: byKind}
}

// Untrack removes a previously tracked asset from group.
func (m *MemoryTracker) Untrack(group, name string) {
	if m == nil || group == "" || name == "" {
		return
	}
	m.mu.Lock()
	if assets := m.groups[group]; assets != nil {
		if prev, ok := assets[name]; ok {
			m.totalBytes -= prev.bytes
			delete(assets, name)
			if len(assets) == 0 {
				delete(m.groups, group)
			}
		}
		if m.budgets[group] == 0 || m.groupBytesLocked(group) <= m.budgets[group] {
			m.groupOver[group] = false
		}
	} else {
		m.groupOver[group] = false
	}
	if m.totalBudget == 0 || m.totalBytes <= m.totalBudget {
		m.totalOver = false
	}
	m.mu.Unlock()
}

// TrackAtlasPage records a runtime atlas page in group under AssetAtlas.
// It implements sprite.MemoryReporter so a MemoryTracker can be passed directly to sprite.DynamicAtlasOptions.Memory.
func (m *MemoryTracker) TrackAtlasPage(group, name string, bytes int64) {
	m.Track(group, name, AssetAtlas, bytes)
}

// UntrackAtlasPage removes a previously tracked runtime atlas page from group.
// It implements sprite.MemoryReporter.
func (m *MemoryTracker) UntrackAtlasPage(group, name string) {
	m.Untrack(group, name)
}

// TrackAsset records or updates an asset named name in group under kind
// ("image", "atlas", "audio", or "other") with size in bytes.
// It implements assets.MemoryTracker so a MemoryTracker can be passed directly
// to assets.WithMemoryTracker without pkg/assets importing gamedebug.
func (m *MemoryTracker) TrackAsset(group, name, kind string, bytes int64) {
	var k AssetKind
	switch kind {
	case "image":
		k = AssetImage
	case "atlas":
		k = AssetAtlas
	case "audio":
		k = AssetAudio
	default:
		k = AssetOther
	}
	m.Track(group, name, k, bytes)
}

// ReleaseGroup drops all tracked assets and bytes belonging to group. Any configured budget for group is retained.
func (m *MemoryTracker) ReleaseGroup(group string) {
	if m == nil || group == "" {
		return
	}
	m.mu.Lock()
	if assets := m.groups[group]; assets != nil {
		for _, a := range assets {
			m.totalBytes -= a.bytes
		}
		delete(m.groups, group)
	}
	m.groupOver[group] = false
	if m.totalBytes < 0 {
		m.totalBytes = 0
	}
	if m.totalBudget == 0 || m.totalBytes <= m.totalBudget {
		m.totalOver = false
	}
	m.mu.Unlock()
}

// SetBudget sets the maximum allowed bytes for group. Passing maxBytes <= 0 removes the budget for group.
func (m *MemoryTracker) SetBudget(group string, maxBytes int64) {
	if m == nil || group == "" {
		return
	}
	m.mu.Lock()
	if maxBytes <= 0 {
		delete(m.budgets, group)
		m.groupOver[group] = false
	} else {
		m.budgets[group] = maxBytes
	}
	m.mu.Unlock()
}

// SetTotalBudget sets the maximum allowed total bytes across all groups. Passing maxBytes <= 0 removes the total budget.
func (m *MemoryTracker) SetTotalBudget(maxBytes int64) {
	if m == nil {
		return
	}
	m.mu.Lock()
	if maxBytes <= 0 {
		m.totalBudget = 0
		m.totalOver = false
	} else {
		m.totalBudget = maxBytes
	}
	m.mu.Unlock()
}

// TotalBudget returns the configured total byte budget, or 0 when none is set.
func (m *MemoryTracker) TotalBudget() int64 {
	if m == nil {
		return 0
	}
	m.mu.Lock()
	b := m.totalBudget
	m.mu.Unlock()
	return b
}

// GroupBytes returns the total tracked bytes currently held by group.
func (m *MemoryTracker) GroupBytes(group string) int64 {
	if m == nil || group == "" {
		return 0
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.groupBytesLocked(group)
}

func (m *MemoryTracker) groupBytesLocked(group string) int64 {
	var sum int64
	for _, a := range m.groups[group] {
		sum += a.bytes
	}
	return sum
}

// TotalBytes returns the total tracked bytes across all asset groups.
func (m *MemoryTracker) TotalBytes() int64 {
	if m == nil {
		return 0
	}
	m.mu.Lock()
	total := m.totalBytes
	m.mu.Unlock()
	return total
}

// Groups returns a sorted snapshot of all groups with tracked assets and their per-kind byte breakdowns.
func (m *MemoryTracker) Groups() []GroupMemory {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	if len(m.groups) == 0 {
		return nil
	}
	names := make([]string, 0, len(m.groups))
	for name := range m.groups {
		names = append(names, name)
	}
	sort.Strings(names)

	out := make([]GroupMemory, 0, len(names))
	for _, name := range names {
		assets := m.groups[name]
		byKind := make(map[AssetKind]int64, 4)
		var total int64
		for _, a := range assets {
			total += a.bytes
			byKind[a.kind] += a.bytes
		}
		budget := m.budgets[name]
		out = append(out, GroupMemory{
			Group:      name,
			TotalBytes: total,
			Budget:     budget,
			OverBudget: budget > 0 && total > budget,
			Count:      len(assets),
			ByKind:     byKind,
		})
	}
	return out
}

// Assets returns a thread-safe snapshot of every tracked named asset across all groups,
// sorted deterministically by descending Bytes, then ascending Group and Name.
func (m *MemoryTracker) Assets() []MemoryAssetEntry {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	var totalCount int
	for _, assets := range m.groups {
		totalCount += len(assets)
	}
	if totalCount == 0 {
		m.mu.Unlock()
		return nil
	}
	out := make([]MemoryAssetEntry, 0, totalCount)
	for group, assets := range m.groups {
		for name, a := range assets {
			out = append(out, MemoryAssetEntry{
				Group:  group,
				Name:   name,
				Kind:   a.kind,
				Domain: inferAssetMemoryDomain(a.kind, name),
				Bytes:  a.bytes,
			})
		}
	}
	m.mu.Unlock()

	sort.Slice(out, func(i, j int) bool {
		if out[i].Bytes != out[j].Bytes {
			return out[i].Bytes > out[j].Bytes
		}
		if out[i].Group != out[j].Group {
			return out[i].Group < out[j].Group
		}
		return out[i].Name < out[j].Name
	})
	return out
}

func inferAssetMemoryDomain(kind AssetKind, name string) MemoryDomain {
	if kind == AssetImage || kind == AssetAtlas {
		return MemoryDomainVRAM
	}
	if kind == AssetOther {
		switch strings.ToLower(filepath.Ext(name)) {
		case ".glb", ".gltf", ".mesh", ".obj", ".ktx2", ".dds", ".png", ".jpg", ".jpeg", ".webp", ".hdr", ".exr":
			return MemoryDomainVRAM
		}
	}
	return kind.MemoryDomain()
}

// CheckBudget returns an error if group has a configured budget and its tracked bytes exceed that budget.
func (m *MemoryTracker) CheckBudget(group string) error {
	if m == nil || group == "" {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	budget := m.budgets[group]
	if budget <= 0 {
		return nil
	}
	used := m.groupBytesLocked(group)
	if used > budget {
		return fmt.Errorf("gamedebug: asset group %q uses %d bytes (%s), exceeding budget %d bytes (%s)", group, used, formatBytes(used), budget, formatBytes(budget))
	}
	return nil
}

// CheckAllBudgets validates the total budget and every configured per-group budget, returning a joined error if any are exceeded.
func (m *MemoryTracker) CheckAllBudgets() error {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	var errs []error
	if m.totalBudget > 0 && m.totalBytes > m.totalBudget {
		errs = append(errs, fmt.Errorf("gamedebug: total asset memory %d bytes (%s) exceeds budget %d bytes (%s)", m.totalBytes, formatBytes(m.totalBytes), m.totalBudget, formatBytes(m.totalBudget)))
	}

	budgeted := make([]string, 0, len(m.budgets))
	for group := range m.budgets {
		budgeted = append(budgeted, group)
	}
	sort.Strings(budgeted)
	for _, group := range budgeted {
		budget := m.budgets[group]
		if budget <= 0 {
			continue
		}
		used := m.groupBytesLocked(group)
		if used > budget {
			errs = append(errs, fmt.Errorf("gamedebug: asset group %q uses %d bytes (%s), exceeding budget %d bytes (%s)", group, used, formatBytes(used), budget, formatBytes(budget)))
		}
	}
	return errors.Join(errs...)
}

func formatBytes(b int64) string {
	switch {
	case b >= 1<<30:
		return fmt.Sprintf("%.2f GB", float64(b)/float64(1<<30))
	case b >= 1<<20:
		return fmt.Sprintf("%.2f MB", float64(b)/float64(1<<20))
	case b >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(b)/float64(1<<10))
	default:
		return fmt.Sprintf("%d B", b)
	}
}
