//go:build !release

package assets

import (
	"bytes"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"math"
	"reflect"

	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
	_ "golang.org/x/image/webp"
)

type memoryState struct {
	tracker  MemoryTracker
	onBudget func(group string, err error)
}

// WithMemoryTracker reports each successfully loaded group asset's decoded size
// to tracker (such as a *gamedebug.MemoryTracker). Tracking and budget
// callbacks are compiled out in release builds.
func WithMemoryTracker(tracker MemoryTracker) Option {
	return func(m *Manager) {
		if tracker == nil {
			m.memory.tracker = nil
			return
		}
		if v := reflect.ValueOf(tracker); v.Kind() == reflect.Pointer && v.IsNil() {
			m.memory.tracker = nil
			return
		}
		m.memory.tracker = tracker
	}
}

// WithOnBudget sets the callback invoked when a load or reload crosses a group's budget or the total budget. The group argument is empty for the total budget. Loading continues, and a callback fires again only after usage returns within its budget and crosses it again. It is compiled out in release builds.
func WithOnBudget(fn func(group string, err error)) Option {
	return func(m *Manager) { m.memory.onBudget = fn }
}

func prefetchImage(cx *core.Scope, src core.ImageSource, done func(core.Size, bool)) {
	cx.ImageSize(src, func(pixels core.Size, err error) { done(pixels, err == nil) })
}

func (m *Manager) trackAtlasMemory(g *Group, spec assetSpec) {
	m.trackMemory(g.name, spec.name, "atlas", decodedAtlasBytes(g.atlases[spec.name]))
}

func (m *Manager) trackImageMemory(g *Group, spec assetSpec, pixels core.Size) {
	bytes := estimateRGBA8Bytes(int(pixels.Width), int(pixels.Height))
	if bytes == 0 {
		bytes = decodedImageBytes(g.images[spec.name])
	}
	m.trackMemory(g.name, spec.name, "image", bytes)
}

func (m *Manager) trackSoundMemory(g *Group, spec assetSpec) {
	var bytes int64
	if s := g.sounds[spec.name]; s != nil {
		// NSGo currently exposes a sound's duration but not its decoded frame layout. Match GroupStats' PCM estimate until the platform reports exact decoded bytes.
		bytes = int64(math.Round(s.Duration().Seconds() * 44100 * 2 * 2))
	}
	m.trackMemory(g.name, spec.name, "audio", bytes)
}

func (m *Manager) trackBytesMemory(g *Group, spec assetSpec) {
	m.trackMemory(g.name, spec.name, "other", int64(len(g.bytes[spec.name])))
}

func (m *Manager) trackCustomMemory(g *Group, spec assetSpec, value any, rawBytes, sizedBytes int64, sized bool) {
	bytes := sizedBytes
	if !sized {
		bytes = estimateCustomBytes(value, rawBytes)
	}
	m.trackMemory(g.name, spec.name, "other", bytes)
}

func (m *Manager) trackResourceMemory(g *Group, spec assetSpec, rawBytes int64) {
	m.trackMemory(g.name, spec.name, "other", rawBytes)
}

func (m *Manager) trackReloadedMemory(g *Group, spec assetSpec) {
	switch spec.kind {
	case kindAtlas:
		m.trackAtlasMemory(g, spec)
	case kindImage:
		m.trackImageMemory(g, spec, core.Size{})
	case kindBytes:
		m.trackBytesMemory(g, spec)
	case kindSound:
		m.trackSoundMemory(g, spec)
	}
}

func (m *Manager) releaseGroupMemory(group string) {
	if m.memory.tracker != nil {
		m.memory.tracker.ReleaseGroup(group)
	}
}

func (m *Manager) trackMemory(group, name, kind string, bytes int64) {
	tracker := m.memory.tracker
	if tracker == nil {
		return
	}
	groupWasOver := tracker.CheckBudget(group) != nil
	totalWasOver := tracker.CheckAllBudgets() != nil && tracker.TotalBudget() > 0 && tracker.TotalBytes() > tracker.TotalBudget()
	tracker.TrackAsset(group, name, kind, bytes)
	if m.memory.onBudget == nil {
		return
	}
	if err := tracker.CheckBudget(group); !groupWasOver && err != nil {
		m.memory.onBudget(group, err)
	}
	if budget := tracker.TotalBudget(); !totalWasOver && budget > 0 && tracker.TotalBytes() > budget {
		m.memory.onBudget("", fmt.Errorf("assets: total decoded asset memory %d bytes exceeds budget %d bytes", tracker.TotalBytes(), budget))
	}
}

func estimateRGBA8Bytes(w, h int) int64 {
	if w <= 0 || h <= 0 {
		return 0
	}
	return int64(w) * int64(h) * 4
}

func decodedAtlasBytes(a *sprite.Atlas) int64 {
	if a == nil {
		return 0
	}
	if len(a.Image.Data) > 0 {
		if bytes := decodedImageBytes(a.Image); bytes > 0 {
			return bytes
		}
	}
	if bytes := estimateRGBA8Bytes(a.PageWidth, a.PageHeight); bytes > 0 {
		return bytes
	}
	return decodedImageBytes(a.Image)
}

func decodedImageBytes(img core.ImageSource) int64 {
	if img.Pixels != nil {
		return estimateRGBA8Bytes(img.Pixels.Rect.Dx(), img.Pixels.Rect.Dy())
	}
	if len(img.Data) > 0 {
		if cfg, _, err := image.DecodeConfig(bytes.NewReader(img.Data)); err == nil {
			if bytes := estimateRGBA8Bytes(cfg.Width, cfg.Height); bytes > 0 {
				return bytes
			}
		}
	}
	if img.Size.Width > 0 && img.Size.Height > 0 {
		density := float64(img.Density())
		if density <= 0 {
			density = 1
		}
		width := int(math.Ceil(float64(img.Size.Width) * density))
		height := int(math.Ceil(float64(img.Size.Height) * density))
		return estimateRGBA8Bytes(width, height)
	}
	return 0
}
