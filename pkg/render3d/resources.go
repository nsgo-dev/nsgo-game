package render3d

import (
	"cmp"
	"slices"
	"sync"
	"sync/atomic"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// GPUResourceKind classifies a live GPU allocation reported by [Resources].
type GPUResourceKind string

const (
	// GPUResourceTexture identifies a GPU texture or render target attachment.
	GPUResourceTexture GPUResourceKind = "texture"
	// GPUResourceBuffer identifies a GPU vertex, index, uniform, instance, or storage buffer.
	GPUResourceBuffer GPUResourceKind = "buffer"
)

// GPUResource describes one live GPU texture or buffer owned by render3d.
type GPUResource struct {
	Label  string          `json:"label"`
	Kind   GPUResourceKind `json:"kind"`
	Bytes  uint64          `json:"bytes"`
	Format string          `json:"format,omitempty"`
	Owner  string          `json:"owner"`
}

type gpuResourceRegistry struct {
	mu           sync.RWMutex
	entries      map[uint64]GPUResource
	textureBytes atomic.Uint64
	bufferBytes  atomic.Uint64
	nextID       atomic.Uint64
}

var liveGPUResources gpuResourceRegistry

func trackGPUResource(cx *core.Scope, res GPUResource) uint64 {
	if res.Bytes == 0 {
		return 0
	}
	if res.Label == "" {
		res.Label = "render3d.resource"
	}
	if res.Owner == "" {
		res.Owner = "render3d"
	}
	id := liveGPUResources.nextID.Add(1)
	liveGPUResources.mu.Lock()
	if liveGPUResources.entries == nil {
		liveGPUResources.entries = make(map[uint64]GPUResource, 32)
	}
	liveGPUResources.entries[id] = res
	addResourceBytesLocked(res.Kind, res.Bytes)
	liveGPUResources.mu.Unlock()
	if cx != nil {
		cx.Cleanup(func() {
			untrackGPUResource(id)
		})
	}
	return id
}

func updateGPUResource(id uint64, res GPUResource) {
	if id == 0 {
		return
	}
	if res.Label == "" {
		res.Label = "render3d.resource"
	}
	if res.Owner == "" {
		res.Owner = "render3d"
	}
	liveGPUResources.mu.Lock()
	if prev, ok := liveGPUResources.entries[id]; ok {
		subResourceBytesLocked(prev.Kind, prev.Bytes)
		if res.Bytes == 0 {
			delete(liveGPUResources.entries, id)
		} else {
			liveGPUResources.entries[id] = res
			addResourceBytesLocked(res.Kind, res.Bytes)
		}
	}
	liveGPUResources.mu.Unlock()
}

func setGPUResourceOwner(id uint64, owner string) {
	if id == 0 || owner == "" {
		return
	}
	liveGPUResources.mu.Lock()
	if prev, ok := liveGPUResources.entries[id]; ok {
		prev.Owner = owner
		liveGPUResources.entries[id] = prev
	}
	liveGPUResources.mu.Unlock()
}

func untrackGPUResource(id uint64) {
	if id == 0 {
		return
	}
	liveGPUResources.mu.Lock()
	if prev, ok := liveGPUResources.entries[id]; ok {
		delete(liveGPUResources.entries, id)
		subResourceBytesLocked(prev.Kind, prev.Bytes)
	}
	liveGPUResources.mu.Unlock()
}

func addResourceBytesLocked(kind GPUResourceKind, n uint64) {
	switch kind {
	case GPUResourceTexture:
		liveGPUResources.textureBytes.Add(n)
	case GPUResourceBuffer:
		liveGPUResources.bufferBytes.Add(n)
	}
}

func subResourceBytesLocked(kind GPUResourceKind, n uint64) {
	switch kind {
	case GPUResourceTexture:
		liveGPUResources.textureBytes.Add(^uint64(n - 1))
	case GPUResourceBuffer:
		liveGPUResources.bufferBytes.Add(^uint64(n - 1))
	}
}

// trackRenderTargetAttachments tracks a render target's color (including MSAA resolve) and optional depth attachments with exact per-attachment formats and byte sizes matching RenderTexture.ByteSize.
func trackRenderTargetAttachments(cx *core.Scope, label, owner string, width, height uint32, colorFmt, depthFmt gpu.TextureFormat, sampleCount int) (colorID, depthID uint64) {
	return trackRenderTextureAttachments(cx, label, owner, width, height, 1, 1, colorFmt, depthFmt, sampleCount)
}

func renderTextureAttachmentBytes(width, height, mipLevels, layers uint32, colorFmt, depthFmt gpu.TextureFormat, sampleCount int) (colorBytes, depthBytes uint64) {
	if width == 0 || height == 0 {
		return 0, 0
	}
	samples := uint64(max(sampleCount, 1))
	mips := max(mipLevels, 1)
	layerCount := uint64(max(layers, 1))
	if colorFmt != gpu.FormatUndefined {
		var mipChainBytes uint64
		for lvl := range mips {
			mw, mh := gpu.MipSize(width, height, lvl)
			mipChainBytes += colorFmt.ByteSize(mw, mh)
		}
		if samples > 1 {
			colorBytes = colorFmt.ByteSize(width, height)*samples + mipChainBytes*layerCount
		} else {
			colorBytes = mipChainBytes * layerCount
		}
	}
	if depthFmt != gpu.FormatUndefined {
		depthBytes = depthFmt.ByteSize(width, height) * samples
	}
	return colorBytes, depthBytes
}

func trackRenderTextureAttachments(cx *core.Scope, label, owner string, width, height, mipLevels, layers uint32, colorFmt, depthFmt gpu.TextureFormat, sampleCount int) (colorID, depthID uint64) {
	colorBytes, depthBytes := renderTextureAttachmentBytes(width, height, mipLevels, layers, colorFmt, depthFmt, sampleCount)
	if colorBytes > 0 {
		colorLabel := label
		if depthFmt != gpu.FormatUndefined && label != "" {
			colorLabel = label + ".color"
		}
		colorID = trackGPUResource(cx, GPUResource{
			Label:  colorLabel,
			Kind:   GPUResourceTexture,
			Bytes:  colorBytes,
			Format: colorFmt.String(),
			Owner:  owner,
		})
	}
	if depthBytes > 0 {
		depthLabel := label
		if colorFmt != gpu.FormatUndefined && label != "" {
			depthLabel = label + ".depth"
		}
		depthID = trackGPUResource(cx, GPUResource{
			Label:  depthLabel,
			Kind:   GPUResourceTexture,
			Bytes:  depthBytes,
			Format: depthFmt.String(),
			Owner:  owner,
		})
	}
	return colorID, depthID
}

// Resources returns a deterministic snapshot of all live GPU textures and buffers currently tracked by render3d, sorted by Bytes descending (then Kind, Owner, Label, Format ascending).
//
// The sum of Bytes for [GPUResourceTexture] and [GPUResourceBuffer] entries equals [RenderStats.TextureBytes] and [RenderStats.BufferBytes] respectively.
func Resources() []GPUResource {
	liveGPUResources.mu.RLock()
	n := len(liveGPUResources.entries)
	if n == 0 {
		liveGPUResources.mu.RUnlock()
		return nil
	}
	out := make([]GPUResource, 0, n)
	for _, r := range liveGPUResources.entries {
		out = append(out, r)
	}
	liveGPUResources.mu.RUnlock()
	sortGPUResources(out)
	return out
}

func sortGPUResources(resources []GPUResource) {
	slices.SortFunc(resources, func(a, b GPUResource) int {
		if c := cmp.Compare(b.Bytes, a.Bytes); c != 0 {
			return c
		}
		if c := cmp.Compare(a.Kind, b.Kind); c != 0 {
			return c
		}
		if c := cmp.Compare(a.Owner, b.Owner); c != 0 {
			return c
		}
		if c := cmp.Compare(a.Label, b.Label); c != 0 {
			return c
		}
		return cmp.Compare(a.Format, b.Format)
	})
}

// ResourceTotals returns the current live GPU texture and buffer memory totals in bytes in O(1) time with zero allocations.
func ResourceTotals() (textureBytes, bufferBytes uint64) {
	return liveGPUResources.textureBytes.Load(), liveGPUResources.bufferBytes.Load()
}

// ResourceTotalsFromList sums texture and buffer byte totals from a slice of [GPUResource].
func ResourceTotalsFromList(resources []GPUResource) (textureBytes, bufferBytes uint64) {
	for _, r := range resources {
		switch r.Kind {
		case GPUResourceTexture:
			textureBytes += r.Bytes
		case GPUResourceBuffer:
			bufferBytes += r.Bytes
		}
	}
	return textureBytes, bufferBytes
}

type trackedResourceSet struct {
	ids      [12]uint64
	n        uint8
	overflow *[]uint64 // pointer keeps containing structs comparable
}

func (s *trackedResourceSet) record(id uint64) {
	if id == 0 {
		return
	}
	if int(s.n) < len(s.ids) {
		s.ids[s.n] = id
		s.n++
		return
	}
	if s.overflow == nil {
		extra := make([]uint64, 0, 8)
		s.overflow = &extra
	}
	*s.overflow = append(*s.overflow, id)
}

func (s *trackedResourceSet) add(cx *core.Scope, res GPUResource) uint64 {
	id := trackGPUResource(cx, res)
	s.record(id)
	return id
}

func (s *trackedResourceSet) addRenderTarget(cx *core.Scope, label, owner string, width, height uint32, colorFmt, depthFmt gpu.TextureFormat, sampleCount int) {
	cID, dID := trackRenderTargetAttachments(cx, label, owner, width, height, colorFmt, depthFmt, sampleCount)
	s.record(cID)
	s.record(dID)
}

func (s *trackedResourceSet) release() {
	for i := range int(s.n) {
		untrackGPUResource(s.ids[i])
		s.ids[i] = 0
	}
	s.n = 0
	if s.overflow != nil {
		for _, id := range *s.overflow {
			untrackGPUResource(id)
		}
		*s.overflow = (*s.overflow)[:0]
	}
}
