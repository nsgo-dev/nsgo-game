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
	// GPUResourcePipeline identifies a compiled GPU render or compute pipeline.
	GPUResourcePipeline GPUResourceKind = "pipeline"
)

// String returns the canonical string identifier for k.
func (k GPUResourceKind) String() string {
	return string(k)
}

// GPUResource describes one live GPU texture, buffer, or pipeline owned by render3d.
type GPUResource struct {
	Label  string          `json:"label"`
	Kind   GPUResourceKind `json:"kind"`
	Bytes  uint64          `json:"bytes"`
	Format string          `json:"format,omitempty"`
	Owner  string          `json:"owner"`
}

// GPUResourceSummary holds O(1) live GPU resource counts and byte totals reported by [ResourceSummary] and [ResourceSummaryFromList].
type GPUResourceSummary struct {
	TextureCount  int    `json:"texture_count"`
	BufferCount   int    `json:"buffer_count"`
	PipelineCount int    `json:"pipeline_count"`
	TextureBytes  uint64 `json:"texture_bytes"`
	BufferBytes   uint64 `json:"buffer_bytes"`
}

type validatableResource interface {
	Valid() bool
}

type rawTrackedEntry struct {
	id     uint64
	handle validatableResource
}

type gpuResourceRegistry struct {
	mu            sync.RWMutex
	entries       map[uint64]GPUResource
	rawEntries    []rawTrackedEntry
	rawIndex      map[uint64]int
	rawCount      atomic.Int64
	textureCount  atomic.Int64
	bufferCount   atomic.Int64
	pipelineCount atomic.Int64
	textureBytes  atomic.Uint64
	bufferBytes   atomic.Uint64
	nextID        atomic.Uint64
}

var liveGPUResources gpuResourceRegistry

func trackGPUResource(cx *core.Scope, res GPUResource) uint64 {
	if res.Kind != GPUResourcePipeline && res.Bytes == 0 {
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
	addResourceMetricsLocked(res.Kind, res.Bytes)
	liveGPUResources.mu.Unlock()
	if cx != nil {
		cx.Cleanup(func() {
			untrackGPUResource(id)
		})
	}
	return id
}

func trackGPUPipeline(cx *core.Scope, label, owner string) uint64 {
	if label == "" {
		label = "render3d.pipeline"
	}
	return trackGPUResource(cx, GPUResource{
		Label: label,
		Kind:  GPUResourcePipeline,
		Owner: owner,
	})
}

// trackRawGPUResource tracks a raw NSGo GPU handle (such as *gpu.Texture or *gpu.Pipeline) returned directly to callers without a render3d wrapper struct. In addition to scope cleanup, live queries prune any entry whose handle became invalid after caller Close() or device loss.
func trackRawGPUResource(cx *core.Scope, handle validatableResource, res GPUResource) uint64 {
	if handle == nil || !handle.Valid() {
		return 0
	}
	if res.Kind != GPUResourcePipeline && res.Bytes == 0 {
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
	if liveGPUResources.rawIndex == nil {
		liveGPUResources.rawIndex = make(map[uint64]int, 8)
	}
	liveGPUResources.entries[id] = res
	addResourceMetricsLocked(res.Kind, res.Bytes)
	liveGPUResources.rawIndex[id] = len(liveGPUResources.rawEntries)
	liveGPUResources.rawEntries = append(liveGPUResources.rawEntries, rawTrackedEntry{id: id, handle: handle})
	liveGPUResources.rawCount.Store(int64(len(liveGPUResources.rawEntries)))
	liveGPUResources.mu.Unlock()
	if cx != nil {
		cx.Cleanup(func() {
			untrackGPUResource(id)
		})
	}
	return id
}

func trackRawGPUPipeline(cx *core.Scope, pipe *gpu.Pipeline, label, owner string) uint64 {
	if pipe == nil {
		return 0
	}
	if label == "" {
		label = "render3d.pipeline"
	}
	return trackRawGPUResource(cx, pipe, GPUResource{
		Label: label,
		Kind:  GPUResourcePipeline,
		Owner: owner,
	})
}

func (r *gpuResourceRegistry) removeRawLocked(id uint64) {
	if r.rawIndex == nil {
		return
	}
	idx, ok := r.rawIndex[id]
	if !ok {
		return
	}
	last := len(r.rawEntries) - 1
	if idx != last {
		moved := r.rawEntries[last]
		r.rawEntries[idx] = moved
		r.rawIndex[moved.id] = idx
	}
	r.rawEntries[last] = rawTrackedEntry{}
	r.rawEntries = r.rawEntries[:last]
	delete(r.rawIndex, id)
	r.rawCount.Store(int64(len(r.rawEntries)))
}

func (r *gpuResourceRegistry) pruneInvalidRaw() {
	r.mu.RLock()
	hasInvalid := false
	for i := range r.rawEntries {
		if !r.rawEntries[i].handle.Valid() {
			hasInvalid = true
			break
		}
	}
	r.mu.RUnlock()
	if !hasInvalid {
		return
	}

	r.mu.Lock()
	i := 0
	for i < len(r.rawEntries) {
		if r.rawEntries[i].handle.Valid() {
			i++
			continue
		}
		id := r.rawEntries[i].id
		r.removeRawLocked(id)
		if prev, ok := r.entries[id]; ok {
			delete(r.entries, id)
			subResourceMetricsLocked(prev.Kind, prev.Bytes)
		}
	}
	r.mu.Unlock()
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
		subResourceMetricsLocked(prev.Kind, prev.Bytes)
		if res.Kind != GPUResourcePipeline && res.Bytes == 0 {
			delete(liveGPUResources.entries, id)
			liveGPUResources.removeRawLocked(id)
		} else {
			liveGPUResources.entries[id] = res
			addResourceMetricsLocked(res.Kind, res.Bytes)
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
		subResourceMetricsLocked(prev.Kind, prev.Bytes)
	}
	liveGPUResources.removeRawLocked(id)
	liveGPUResources.mu.Unlock()
}

func addResourceMetricsLocked(kind GPUResourceKind, n uint64) {
	switch kind {
	case GPUResourceTexture:
		liveGPUResources.textureCount.Add(1)
		liveGPUResources.textureBytes.Add(n)
	case GPUResourceBuffer:
		liveGPUResources.bufferCount.Add(1)
		liveGPUResources.bufferBytes.Add(n)
	case GPUResourcePipeline:
		liveGPUResources.pipelineCount.Add(1)
	}
}

func subResourceMetricsLocked(kind GPUResourceKind, n uint64) {
	switch kind {
	case GPUResourceTexture:
		liveGPUResources.textureCount.Add(-1)
		if n > 0 {
			liveGPUResources.textureBytes.Add(^uint64(n - 1))
		}
	case GPUResourceBuffer:
		liveGPUResources.bufferCount.Add(-1)
		if n > 0 {
			liveGPUResources.bufferBytes.Add(^uint64(n - 1))
		}
	case GPUResourcePipeline:
		liveGPUResources.pipelineCount.Add(-1)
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

// Resources returns a deterministic snapshot of all live GPU textures, buffers, and pipelines currently tracked by render3d, sorted by Bytes descending (then Kind, Owner, Label, Format ascending).
//
// The counts and byte sums match [ResourceSummary] and the texture/buffer byte sums equal [RenderStats.TextureBytes] and [RenderStats.BufferBytes] respectively.
func Resources() []GPUResource {
	if liveGPUResources.rawCount.Load() > 0 {
		liveGPUResources.pruneInvalidRaw()
	}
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

// ResourceSummary returns the current live GPU texture, buffer, and pipeline counts along with texture and buffer memory totals in bytes in O(1) time with zero allocations.
func ResourceSummary() GPUResourceSummary {
	if liveGPUResources.rawCount.Load() > 0 {
		liveGPUResources.pruneInvalidRaw()
	}
	return GPUResourceSummary{
		TextureCount:  int(liveGPUResources.textureCount.Load()),
		BufferCount:   int(liveGPUResources.bufferCount.Load()),
		PipelineCount: int(liveGPUResources.pipelineCount.Load()),
		TextureBytes:  liveGPUResources.textureBytes.Load(),
		BufferBytes:   liveGPUResources.bufferBytes.Load(),
	}
}

// ResourceSummaryFromList computes texture, buffer, and pipeline counts and texture/buffer byte totals from a slice of [GPUResource].
func ResourceSummaryFromList(resources []GPUResource) GPUResourceSummary {
	var s GPUResourceSummary
	for _, r := range resources {
		switch r.Kind {
		case GPUResourceTexture:
			s.TextureCount++
			s.TextureBytes += r.Bytes
		case GPUResourceBuffer:
			s.BufferCount++
			s.BufferBytes += r.Bytes
		case GPUResourcePipeline:
			s.PipelineCount++
		}
	}
	return s
}

// ResourceTotals returns the current live GPU texture and buffer memory totals in bytes in O(1) time with zero allocations.
func ResourceTotals() (textureBytes, bufferBytes uint64) {
	if liveGPUResources.rawCount.Load() > 0 {
		liveGPUResources.pruneInvalidRaw()
	}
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

func (s *trackedResourceSet) addPipeline(cx *core.Scope, label, owner string) uint64 {
	id := trackGPUPipeline(cx, label, owner)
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
