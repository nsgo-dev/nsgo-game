package render3d

import (
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// ErrInvalidVideoTexture is wrapped by every error [VideoFrame.Validate],
// [VideoTextureOptions.Validate], [NewVideoTexture], [NewFrameSequenceSource],
// [VideoTexture.Update], [VideoTexture.UpdatePass], [VideoTexture.Seek],
// [VideoTexture.SetPlaybackRate], [ImportExternalTexture], and
// [NewEquirectangularSkyboxPipeline] return for malformed video data, options,
// or handles.
var ErrInvalidVideoTexture = errors.New("render3d: invalid video texture")

const videoTextureResourceOwner = "video_texture"

// VideoFrameFormat selects the pixel or GPU plane layout of a decoded [VideoFrame].
type VideoFrameFormat uint8

const (
	// VideoFrameRGBA8 holds 8-bit straight-alpha RGBA bytes in [VideoFrame.Data]
	// (with optional row padding in [VideoFrame.Stride]).
	VideoFrameRGBA8 VideoFrameFormat = iota
	// VideoFrameI420 holds planar 4:2:0 YCbCr as three R8 planes: full-resolution
	// luma [VideoFrame.Data] (Stride), half-resolution Cb [VideoFrame.U] (UStride),
	// and half-resolution Cr [VideoFrame.V] (VStride).
	VideoFrameI420
	// VideoFrameNV12 holds semi-planar 4:2:0 YCbCr as full-resolution R8 luma
	// [VideoFrame.Data] (Stride) and half-resolution interleaved RG8 chroma
	// [VideoFrame.UV] (UVStride).
	VideoFrameNV12
	// VideoFrameExternal references a caller-managed [*gpu.Texture] handle in
	// [VideoFrame.External] (for example from [gpu.Device.ImportTexture]). When
	// [VideoFrame.ExternalUV] is nil, External is wrapped zero-copy via
	// [WrapGPUTexture]. When ExternalUV is non-nil, External (luma R8) and
	// ExternalUV (interleaved chroma RG8) are converted on the GPU via
	// [VideoYUVNV12WGSL] without copying pixels through CPU memory.
	VideoFrameExternal
)

// String returns the human-readable name of f.
func (f VideoFrameFormat) String() string {
	switch f {
	case VideoFrameRGBA8:
		return "RGBA8"
	case VideoFrameI420:
		return "I420"
	case VideoFrameNV12:
		return "NV12"
	case VideoFrameExternal:
		return "External"
	default:
		return fmt.Sprintf("VideoFrameFormat(%d)", f)
	}
}

// VideoColorSpace selects the YCbCr-to-RGB color matrix used for YUV frames.
type VideoColorSpace uint8

const (
	// VideoColorBT709 selects ITU-R BT.709 (HD/UHD standard, default).
	VideoColorBT709 VideoColorSpace = iota
	// VideoColorBT601 selects ITU-R BT.601 (SD standard).
	VideoColorBT601
)

// String returns the human-readable name of c.
func (c VideoColorSpace) String() string {
	switch c {
	case VideoColorBT709:
		return "BT.709"
	case VideoColorBT601:
		return "BT.601"
	default:
		return fmt.Sprintf("VideoColorSpace(%d)", c)
	}
}

// VideoColorRange selects the quantization range of YCbCr video samples.
type VideoColorRange uint8

const (
	// VideoRangeLimited selects studio/video range: Y in [16..235], Cb/Cr in [16..240] (default).
	VideoRangeLimited VideoColorRange = iota
	// VideoRangeFull selects full 8-bit range: Y, Cb, Cr in [0..255].
	VideoRangeFull
)

// String returns the human-readable name of r.
func (r VideoColorRange) String() string {
	switch r {
	case VideoRangeLimited:
		return "Limited"
	case VideoRangeFull:
		return "Full"
	default:
		return fmt.Sprintf("VideoColorRange(%d)", r)
	}
}

// VideoPlaybackState reports the transport state of a [VideoTexture].
type VideoPlaybackState uint8

const (
	// VideoStateStopped means playback is stopped and [VideoTexture.Update] does not advance or upload.
	VideoStateStopped VideoPlaybackState = iota
	// VideoStatePlaying means playback advances with dt and uploads newly available frames.
	VideoStatePlaying
	// VideoStatePaused holds the current playback timestamp and frame with zero GPU uploads until resumed or sought.
	VideoStatePaused
)

// String returns the human-readable name of s.
func (s VideoPlaybackState) String() string {
	switch s {
	case VideoStateStopped:
		return "Stopped"
	case VideoStatePlaying:
		return "Playing"
	case VideoStatePaused:
		return "Paused"
	default:
		return fmt.Sprintf("VideoPlaybackState(%d)", s)
	}
}

// VideoFrame describes one decoded video frame returned by a [VideoFrameSource].
//
// Set a monotonically increasing non-zero Sequence whenever a newly decoded frame arrives so
// [VideoTexture] can skip redundant GPU uploads in O(1). When Sequence is zero, consecutive
// acquires with matching PTS, format, dimensions, and external handles are also deduplicated.
//
// If Release is non-nil on a frame returned with ok=true from [VideoFrameSource.AcquireFrame],
// [VideoTexture] invokes it once the frame payload is no longer needed (immediately after CPU
// upload for RGBA8/I420/NV12 frames, or when an external texture frame is retired or closed).
type VideoFrame struct {
	Width      uint32
	Height     uint32
	Format     VideoFrameFormat
	ColorSpace VideoColorSpace
	ColorRange VideoColorRange

	// PTS is the presentation timestamp of this frame within the stream.
	PTS time.Duration
	// Sequence identifies this decoded frame revision (0 falls back to PTS/handle deduplication).
	Sequence uint64

	// Data holds RGBA8 texels ([VideoFrameRGBA8]) or luma Y bytes ([VideoFrameI420] / [VideoFrameNV12]).
	Data   []byte
	Stride int // byte distance between consecutive rows of Data; 0 means tightly packed

	// U and V hold half-resolution R8 chroma planes for [VideoFrameI420].
	U       []byte
	UStride int
	V       []byte
	VStride int

	// UV holds the half-resolution interleaved RG8 chroma plane for [VideoFrameNV12].
	UV       []byte
	UVStride int

	// External holds a live single-sampled 2D [*gpu.Texture] with [gpu.TextureSampled] usage for [VideoFrameExternal].
	External *gpu.Texture
	// ExternalUV optionally supplies the half-resolution RG8 chroma plane paired with External (luma R8) for GPU NV12 conversion.
	ExternalUV *gpu.Texture
	// ExternalOwned transfers ownership of External (and ExternalUV) to [VideoTexture], closing them when retired or closed.
	ExternalOwned bool

	// Release is an optional hook called when [VideoTexture] finishes using the frame payload.
	Release func()
}

// Validate checks that f describes a complete, well-formed video frame. Every error wraps [ErrInvalidVideoTexture].
func (f VideoFrame) Validate() error {
	if f.ColorSpace != VideoColorBT709 && f.ColorSpace != VideoColorBT601 {
		return fmt.Errorf("%w: unsupported color space %d", ErrInvalidVideoTexture, f.ColorSpace)
	}
	if f.ColorRange != VideoRangeLimited && f.ColorRange != VideoRangeFull {
		return fmt.Errorf("%w: unsupported color range %d", ErrInvalidVideoTexture, f.ColorRange)
	}
	switch f.Format {
	case VideoFrameRGBA8:
		if f.Width == 0 || f.Height == 0 {
			return fmt.Errorf("%w: RGBA8 dimensions %dx%d must be positive", ErrInvalidVideoTexture, f.Width, f.Height)
		}
		pb := PixelBuffer{
			Width:  int(f.Width),
			Height: int(f.Height),
			Stride: f.Stride,
			Format: gpu.FormatRGBA8Unorm,
			Pixels: f.Data,
		}
		if err := pb.Validate(); err != nil {
			return fmt.Errorf("%w: RGBA8 buffer: %v", ErrInvalidVideoTexture, err)
		}
		return nil

	case VideoFrameI420:
		if f.Width == 0 || f.Height == 0 {
			return fmt.Errorf("%w: I420 dimensions %dx%d must be positive", ErrInvalidVideoTexture, f.Width, f.Height)
		}
		yPB := PixelBuffer{
			Width:  int(f.Width),
			Height: int(f.Height),
			Stride: f.Stride,
			Format: gpu.FormatR8Unorm,
			Pixels: f.Data,
		}
		if err := yPB.Validate(); err != nil {
			return fmt.Errorf("%w: I420 Y plane: %v", ErrInvalidVideoTexture, err)
		}
		cw, ch := chroma420Size(f.Width, f.Height)
		uPB := PixelBuffer{
			Width:  int(cw),
			Height: int(ch),
			Stride: f.UStride,
			Format: gpu.FormatR8Unorm,
			Pixels: f.U,
		}
		if err := uPB.Validate(); err != nil {
			return fmt.Errorf("%w: I420 U plane: %v", ErrInvalidVideoTexture, err)
		}
		vPB := PixelBuffer{
			Width:  int(cw),
			Height: int(ch),
			Stride: f.VStride,
			Format: gpu.FormatR8Unorm,
			Pixels: f.V,
		}
		if err := vPB.Validate(); err != nil {
			return fmt.Errorf("%w: I420 V plane: %v", ErrInvalidVideoTexture, err)
		}
		return nil

	case VideoFrameNV12:
		if f.Width == 0 || f.Height == 0 {
			return fmt.Errorf("%w: NV12 dimensions %dx%d must be positive", ErrInvalidVideoTexture, f.Width, f.Height)
		}
		yPB := PixelBuffer{
			Width:  int(f.Width),
			Height: int(f.Height),
			Stride: f.Stride,
			Format: gpu.FormatR8Unorm,
			Pixels: f.Data,
		}
		if err := yPB.Validate(); err != nil {
			return fmt.Errorf("%w: NV12 Y plane: %v", ErrInvalidVideoTexture, err)
		}
		cw, ch := chroma420Size(f.Width, f.Height)
		uvPB := PixelBuffer{
			Width:  int(cw),
			Height: int(ch),
			Stride: f.UVStride,
			Format: gpu.FormatRG8Unorm,
			Pixels: f.UV,
		}
		if err := uvPB.Validate(); err != nil {
			return fmt.Errorf("%w: NV12 UV plane: %v", ErrInvalidVideoTexture, err)
		}
		return nil

	case VideoFrameExternal:
		if f.External == nil || !f.External.Valid() {
			return fmt.Errorf("%w: external texture is nil or not valid", ErrInvalidVideoTexture)
		}
		td := f.External.Desc()
		if err := validateExternalPlaneDesc("External", td); err != nil {
			return err
		}
		if (f.Width != 0 && f.Width != td.Width) || (f.Height != 0 && f.Height != td.Height) {
			return fmt.Errorf("%w: external frame dimensions %dx%d do not match texture %dx%d", ErrInvalidVideoTexture, f.Width, f.Height, td.Width, td.Height)
		}
		if f.ExternalUV != nil {
			if !f.ExternalUV.Valid() {
				return fmt.Errorf("%w: external UV texture is not valid", ErrInvalidVideoTexture)
			}
			if err := validateExternalPlaneDesc("ExternalUV", f.ExternalUV.Desc()); err != nil {
				return err
			}
		}
		return nil

	default:
		return fmt.Errorf("%w: unsupported video frame format %d", ErrInvalidVideoTexture, f.Format)
	}
}

func isFilterableVideoColorFormat(f gpu.TextureFormat) bool {
	if f == gpu.FormatUndefined || f.IsDepthStencil() {
		return false
	}
	if f.IsCompressed() {
		return true
	}
	switch f {
	case gpu.FormatRGBA8Unorm,
		gpu.FormatRGBA8UnormSRGB,
		gpu.FormatBGRA8Unorm,
		gpu.FormatBGRA8UnormSRGB,
		gpu.FormatRG8Unorm,
		gpu.FormatR8Unorm,
		gpu.FormatRGBA16Float,
		gpu.FormatRG11B10Float,
		gpu.FormatRGB10A2Unorm,
		gpu.FormatR16Unorm,
		gpu.FormatRG16Unorm:
		return true
	default:
		return false
	}
}

func validateExternalPlaneDesc(name string, td gpu.TextureDesc) error {
	if td.Width == 0 || td.Height == 0 {
		return fmt.Errorf("%w: %s dimensions %dx%d must be positive", ErrInvalidVideoTexture, name, td.Width, td.Height)
	}
	if td.Format == gpu.FormatUndefined {
		return fmt.Errorf("%w: %s format is undefined", ErrInvalidVideoTexture, name)
	}
	if td.Format.IsDepthStencil() {
		return fmt.Errorf("%w: %s format %s cannot be depth or stencil", ErrInvalidVideoTexture, name, td.Format)
	}
	if !isFilterableVideoColorFormat(td.Format) {
		return fmt.Errorf("%w: %s format %s is not a filterable color format", ErrInvalidVideoTexture, name, td.Format)
	}
	if td.Dimension != gpu.Dim2D {
		return fmt.Errorf("%w: %s must be Dim2D, got dimension %d", ErrInvalidVideoTexture, name, td.Dimension)
	}
	if td.SampleCount > 1 {
		return fmt.Errorf("%w: %s cannot be multisampled (SampleCount=%d)", ErrInvalidVideoTexture, name, td.SampleCount)
	}
	if td.Usage&gpu.TextureSampled == 0 {
		return fmt.Errorf("%w: %s requires TextureSampled usage", ErrInvalidVideoTexture, name)
	}
	return nil
}

func chroma420Size(w, h uint32) (uint32, uint32) {
	cw := uint32((uint64(w) + 1) / 2)
	ch := uint32((uint64(h) + 1) / 2)
	return cw, ch
}

// VideoFrameSource supplies decoded video frames to a [VideoTexture].
//
// Implementations are pure Go (software video decoders, demux/streaming pipelines,
// hardware-decoder external texture bridges, or in-memory frame sequences).
type VideoFrameSource interface {
	// AcquireFrame returns the frame to present at playback timestamp at.
	// Returning ok=false with err=nil signals that no new frame is ready and keeps
	// the previously uploaded frame displayed with zero GPU uploads.
	AcquireFrame(at time.Duration) (frame VideoFrame, ok bool, err error)

	// Seek repositions the source to playback timestamp at.
	Seek(at time.Duration) error

	// Duration returns the total media duration, or 0 for live/unbounded streams.
	Duration() time.Duration
}

// FrameSequenceSource is an immutable, race-free pure-Go [VideoFrameSource] backed by a fixed
// slice of [VideoFrame] entries, suited to animated textures, cutscene clips, and deterministic tests.
type FrameSequenceSource struct {
	frames   []VideoFrame
	pts      []time.Duration
	duration time.Duration
	fps      float64
}

// NewFrameSequenceSource builds a [FrameSequenceSource] from frames at the given frame rate.
//
// frames must be non-empty. When fps > 0, any frame with PTS == 0 (after index 0) receives
// uniform presentation timestamps i / fps and the total duration is len(frames) / fps unless
// the final frame's explicit PTS exceeds it; fps values whose frame interval or total duration
// would overflow or underflow [time.Duration] return an error wrapping [ErrInvalidVideoTexture].
// When fps == 0, frames must specify non-decreasing PTS values (with a single frame allowed at
// PTS == 0). Frames with Sequence == 0 receive automatic revision numbers strictly greater than
// the maximum explicit Sequence in frames so repeated acquires of the same frame skip GPU uploads
// without colliding with explicit sequence numbers.
func NewFrameSequenceSource(frames []VideoFrame, fps float64) (*FrameSequenceSource, error) {
	if len(frames) == 0 {
		return nil, fmt.Errorf("%w: frame sequence must contain at least one frame", ErrInvalidVideoTexture)
	}
	if math.IsNaN(fps) || math.IsInf(fps, 0) || fps < 0 {
		return nil, fmt.Errorf("%w: invalid fps %v", ErrInvalidVideoTexture, fps)
	}
	var step time.Duration
	if fps > 0 {
		stepF := float64(time.Second) / fps
		if math.IsNaN(stepF) || math.IsInf(stepF, 0) || stepF >= float64(math.MaxInt64) {
			return nil, fmt.Errorf("%w: fps %v frame interval overflows time.Duration", ErrInvalidVideoTexture, fps)
		}
		step = time.Duration(stepF)
		if step <= 0 {
			return nil, fmt.Errorf("%w: fps %v frame interval is smaller than 1ns", ErrInvalidVideoTexture, fps)
		}
		if step > time.Duration(math.MaxInt64)/time.Duration(len(frames)) {
			return nil, fmt.Errorf("%w: fps %v total sequence duration overflows time.Duration", ErrInvalidVideoTexture, fps)
		}
	}
	var maxExplicitSeq uint64
	for _, f := range frames {
		if f.Sequence > maxExplicitSeq {
			maxExplicitSeq = f.Sequence
		}
	}
	nextAutoSeq := maxExplicitSeq
	copied := make([]VideoFrame, len(frames))
	pts := make([]time.Duration, len(frames))
	for i, f := range frames {
		if f.PTS < 0 {
			return nil, fmt.Errorf("%w: frame %d has negative PTS %v", ErrInvalidVideoTexture, i, f.PTS)
		}
		t := f.PTS
		if i > 0 && t == 0 && step > 0 {
			if step > time.Duration(math.MaxInt64)/time.Duration(i) {
				return nil, fmt.Errorf("%w: frame %d PTS overflows time.Duration", ErrInvalidVideoTexture, i)
			}
			t = time.Duration(i) * step
		}
		if i > 0 && t < pts[i-1] {
			return nil, fmt.Errorf("%w: frame %d PTS %v precedes frame %d PTS %v", ErrInvalidVideoTexture, i, t, i-1, pts[i-1])
		}
		f.PTS = t
		if f.Sequence == 0 {
			if nextAutoSeq == math.MaxUint64 {
				return nil, fmt.Errorf("%w: automatic frame sequence number overflow", ErrInvalidVideoTexture)
			}
			nextAutoSeq++
			f.Sequence = nextAutoSeq
		}
		copied[i] = f
		pts[i] = t
	}
	var dur time.Duration
	if step > 0 {
		dur = time.Duration(len(copied)) * step
	}
	if last := pts[len(pts)-1]; last > 0 {
		if step > 0 {
			if last > time.Duration(math.MaxInt64)-step {
				return nil, fmt.Errorf("%w: sequence duration overflows time.Duration", ErrInvalidVideoTexture)
			}
			if end := last + step; end > dur {
				dur = end
			}
		} else if len(pts) > 1 {
			lastDelta := pts[len(pts)-1] - pts[len(pts)-2]
			if lastDelta <= 0 {
				lastDelta = time.Millisecond
			}
			if last > time.Duration(math.MaxInt64)-lastDelta {
				return nil, fmt.Errorf("%w: sequence duration overflows time.Duration", ErrInvalidVideoTexture)
			}
			dur = last + lastDelta
		} else {
			dur = last
		}
	}
	return &FrameSequenceSource{
		frames:   copied,
		pts:      pts,
		duration: dur,
		fps:      fps,
	}, nil
}

// AcquireFrame returns the frame whose presentation timestamp is the largest PTS <= at.
func (s *FrameSequenceSource) AcquireFrame(at time.Duration) (VideoFrame, bool, error) {
	if s == nil || len(s.frames) == 0 {
		return VideoFrame{}, false, nil
	}
	if at < 0 {
		at = 0
	}
	// Binary search for the rightmost index with pts[idx] <= at.
	lo, hi := 0, len(s.pts)-1
	idx := 0
	for lo <= hi {
		mid := lo + (hi-lo)/2
		if s.pts[mid] <= at {
			idx = mid
			lo = mid + 1
		} else {
			hi = mid - 1
		}
	}
	return s.frames[idx], true, nil
}

// Seek is a no-op for [FrameSequenceSource] because [FrameSequenceSource.AcquireFrame] resolves
// timestamps directly from its immutable PTS table.
func (s *FrameSequenceSource) Seek(at time.Duration) error {
	return nil
}

// Duration returns the total playback duration of the sequence.
func (s *FrameSequenceSource) Duration() time.Duration {
	if s == nil {
		return 0
	}
	return s.duration
}

// FrameCount returns the number of frames stored in s.
func (s *FrameSequenceSource) FrameCount() int {
	if s == nil {
		return 0
	}
	return len(s.frames)
}

// FPS returns the configured nominal frame rate (0 when using explicit timestamps only).
func (s *FrameSequenceSource) FPS() float64 {
	if s == nil {
		return 0
	}
	return s.fps
}

// CallbackFrameSource adapts caller-supplied callbacks into a [VideoFrameSource].
type CallbackFrameSource struct {
	Acquire       func(at time.Duration) (VideoFrame, bool, error)
	OnSeek        func(at time.Duration) error
	TotalDuration time.Duration
}

// AcquireFrame delegates to s.Acquire, returning (VideoFrame{}, false, nil) when nil.
func (s *CallbackFrameSource) AcquireFrame(at time.Duration) (VideoFrame, bool, error) {
	if s == nil || s.Acquire == nil {
		return VideoFrame{}, false, nil
	}
	return s.Acquire(at)
}

// Seek delegates to s.OnSeek, returning nil when nil.
func (s *CallbackFrameSource) Seek(at time.Duration) error {
	if s == nil || s.OnSeek == nil {
		return nil
	}
	return s.OnSeek(at)
}

// Duration returns s.TotalDuration (clamped to >= 0).
func (s *CallbackFrameSource) Duration() time.Duration {
	if s == nil || s.TotalDuration < 0 {
		return 0
	}
	return s.TotalDuration
}

// ImportExternalTexture imports an external GPU texture (IOSurface, DMA-BUF, or D3D11 shared
// handle) via [gpu.Device.ImportTexture] scoped to cx and wraps it in a non-owning [*GPUTexture]
// via [WrapGPUTexture].
//
// The underlying imported [*gpu.Texture] belongs to cx (and is released when cx is disposed or
// when gt.Texture().Close() is called); the returned [*GPUTexture] is a non-owning wrapper
// (gt.Owned() == false) and is not added to [Resources]. Returns [gpu.ErrUnsupported] on devices
// without the required [gpu.Features] import capability.
func ImportExternalTexture(cx *core.Scope, dev *gpu.Device, desc gpu.ExternalTextureDesc) (*GPUTexture, error) {
	if cx != nil && cx.Disposed() {
		return nil, fmt.Errorf("%w: owning scope is disposed", ErrInvalidVideoTexture)
	}
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	tex, err := dev.ImportTexture(cx, desc)
	if err != nil {
		return nil, err
	}
	wrapped, err := WrapGPUTexture(tex)
	if err != nil {
		_ = tex.Close()
		return nil, err
	}
	return wrapped, nil
}

// VideoTextureOptions configures [NewVideoTexture].
type VideoTextureOptions struct {
	// Label names GPU textures, buffers, and pipelines in capture tools and [Resources].
	Label string
	// SRGB allocates owned output textures in [gpu.FormatRGBA8UnormSRGB] so 3D PBR and
	// linear-light shaders decode sRGB video frames to linear light on sample. Leave false
	// for display-encoded [gpu.FormatRGBA8Unorm] storage.
	SRGB bool
	// Mipmaps allocates a mipmap chain on owned RGBA8 and YUV-converted textures and
	// regenerates mip levels on each newly uploaded frame using [GPUTexture.GenerateMipmapsPass]
	// (or [GPUTexture.UpdateRegion] / [GPUTexture.UpdateRegionPass] for RGBA8). Ignored for
	// zero-copy single-plane [VideoFrameExternal] frames.
	Mipmaps bool
	// MaxMipLevels caps the mipmap chain when Mipmaps is true; 0 generates the full chain to 1x1.
	MaxMipLevels uint32
	// Loop restarts playback from 0 when CurrentTime reaches the source's Duration.
	Loop bool
	// AutoPlay starts the VideoTexture in [VideoStatePlaying] instead of [VideoStateStopped].
	AutoPlay bool
	// PlaybackRate sets the initial playback speed multiplier (0 defaults to 1.0). Must be finite and >= 0.
	PlaybackRate float64
	// Retained opts static converter pipelines and uniform buffers into NSGo device-loss restoration.
	Retained bool
}

// Validate checks that o contains valid playback options. Every error wraps [ErrInvalidVideoTexture].
func (o VideoTextureOptions) Validate() error {
	if math.IsNaN(o.PlaybackRate) || math.IsInf(o.PlaybackRate, 0) || o.PlaybackRate < 0 {
		return fmt.Errorf("%w: PlaybackRate %v must be finite and non-negative", ErrInvalidVideoTexture, o.PlaybackRate)
	}
	return nil
}

type videoRetiredEntry struct {
	scope      *core.Scope
	ownedTex   *GPUTexture
	yPlane     *gpu.Texture
	uPlane     *gpu.Texture
	vPlane     *gpu.Texture
	uvPlane    *gpu.Texture
	nv12BG     *gpu.BindGroup
	i420BG     *gpu.BindGroup
	extBG      *gpu.BindGroup
	extTex     *gpu.Texture
	extUVTex   *gpu.Texture
	extYOwned  bool
	extUVOwned bool
	extRelease func()
	tracked    trackedResourceSet
}

func (e *videoRetiredEntry) release() error {
	var first error
	record := func(err error) {
		if err != nil && first == nil {
			first = err
		}
	}
	e.tracked.release()
	if e.extBG != nil {
		record(e.extBG.Close())
		e.extBG = nil
	}
	if e.nv12BG != nil {
		record(e.nv12BG.Close())
		e.nv12BG = nil
	}
	if e.i420BG != nil {
		record(e.i420BG.Close())
		e.i420BG = nil
	}
	if e.ownedTex != nil {
		record(e.ownedTex.Close())
		e.ownedTex = nil
	}
	if e.yPlane != nil {
		record(e.yPlane.Close())
		e.yPlane = nil
	}
	if e.uPlane != nil {
		record(e.uPlane.Close())
		e.uPlane = nil
	}
	if e.vPlane != nil {
		record(e.vPlane.Close())
		e.vPlane = nil
	}
	if e.uvPlane != nil {
		record(e.uvPlane.Close())
		e.uvPlane = nil
	}
	if e.extYOwned && e.extTex != nil {
		record(e.extTex.Close())
	}
	if e.extUVOwned && e.extUVTex != nil && (!e.extYOwned || e.extUVTex != e.extTex) {
		record(e.extUVTex.Close())
	}
	e.extTex = nil
	e.extUVTex = nil
	e.extYOwned = false
	e.extUVOwned = false
	if e.extRelease != nil {
		fn := e.extRelease
		e.extRelease = nil
		fn()
	}
	if e.scope != nil {
		disposeScope(e.scope)
		e.scope = nil
	}
	return first
}

type videoFrameResources struct {
	scope    *core.Scope
	ownedTex *GPUTexture
	yPlane   *gpu.Texture
	uPlane   *gpu.Texture
	vPlane   *gpu.Texture
	uvPlane  *gpu.Texture
	nv12BG   *gpu.BindGroup
	i420BG   *gpu.BindGroup
	tracked  trackedResourceSet
}

func (r *videoFrameResources) empty() bool {
	return r.scope == nil && r.ownedTex == nil && r.yPlane == nil && r.uPlane == nil && r.vPlane == nil && r.uvPlane == nil && r.nv12BG == nil && r.i420BG == nil
}

func (r *videoFrameResources) toRetired() videoRetiredEntry {
	return videoRetiredEntry{
		scope:    r.scope,
		ownedTex: r.ownedTex,
		yPlane:   r.yPlane,
		uPlane:   r.uPlane,
		vPlane:   r.vPlane,
		uvPlane:  r.uvPlane,
		nv12BG:   r.nv12BG,
		i420BG:   r.i420BG,
		tracked:  r.tracked,
	}
}

func (r *videoFrameResources) releaseStaging() error {
	var first error
	record := func(err error) {
		if err != nil && first == nil {
			first = err
		}
	}
	r.tracked.release()
	if r.nv12BG != nil {
		record(r.nv12BG.Close())
		r.nv12BG = nil
	}
	if r.i420BG != nil {
		record(r.i420BG.Close())
		r.i420BG = nil
	}
	if r.yPlane != nil {
		record(r.yPlane.Close())
		r.yPlane = nil
	}
	if r.uPlane != nil {
		record(r.uPlane.Close())
		r.uPlane = nil
	}
	if r.vPlane != nil {
		record(r.vPlane.Close())
		r.vPlane = nil
	}
	if r.uvPlane != nil {
		record(r.uvPlane.Close())
		r.uvPlane = nil
	}
	r.tracked = trackedResourceSet{}
	return first
}

func (r *videoFrameResources) release() error {
	e := r.toRetired()
	*r = videoFrameResources{}
	return e.release()
}

// VideoTexture streams decoded video frames from a [VideoFrameSource] into a bindable 3D
// [*GPUTexture] with playback controls, GPU NV12/I420 YCbCr-to-RGB conversion, optional GPU
// mipmap generation, dynamic resolution changes, and zero-copy external texture wrapping.
//
// Inside an active [gpu.View] OnFrame callback (between [gpu.Device.BeginFrame] and
// [gpu.Device.EndFrame]), call [VideoTexture.UpdatePass] with the active [*gpu.Frame] or
// [*gpu.Encoder] so YUV conversion and mipmap passes record directly into the frame without
// calling dev.Submit. Outside an active frame, [VideoTexture.Update] handles standalone uploads
// and submissions automatically. Call [VideoTexture.BeginFrame] at the start of each frame to
// promptly reclaim resources retired by mid-frame resizes, same-target uploads, or external frame
// switches, and call [VideoTexture.Close] (or dispose the owning [*core.Scope]) when finished.
type VideoTexture struct {
	cx        *core.Scope
	baseScope *core.Scope
	dev       *gpu.Device
	devEpoch  uint32
	source    VideoFrameSource
	label     string
	srgb      bool
	mipmaps   bool
	maxMips   uint32
	retained  bool
	outFormat gpu.TextureFormat
	align     uint64

	// Playback state.
	state          VideoPlaybackState
	loop           bool
	playbackRate   float64
	currentTime    time.Duration
	seekPending    bool
	hasFrame       bool
	uploadedFrames uint64
	lastPTS        time.Duration
	lastSeq        uint64
	lastFormat     VideoFrameFormat
	lastColorSpace VideoColorSpace
	lastColorRange VideoColorRange
	lastWidth      uint32
	lastHeight     uint32
	generation     uint64

	// Active texture presented by Texture().
	activeTex *GPUTexture

	// Static YUV converter resources (owned by baseScope, created lazily on first YUV frame).
	yuvSampler  *gpu.Sampler
	yuvParamBuf *gpu.Buffer
	nv12Layout  *gpu.BindGroupLayout
	i420Layout  *gpu.BindGroupLayout
	nv12Pipe    *gpu.Pipeline
	i420Pipe    *gpu.Pipeline
	baseTracked trackedResourceSet

	// Current size-dependent owned output & YUV staging resources.
	frameRes videoFrameResources

	// Current external-texture state (single-plane zero-copy wrap or external NV12 pair).
	extWrap    *GPUTexture
	extTex     *gpu.Texture
	extUVTex   *gpu.Texture
	extYOwned  bool
	extUVOwned bool
	extRelease func()
	extBGScope *core.Scope
	extBG      *gpu.BindGroup
	extBGY     *gpu.Texture
	extBGUV    *gpu.Texture

	// Deferred retirement & per-pass write isolation during UpdatePass.
	lastPassTarget RenderPassTarget
	passWroteOwned bool
	retired        []videoRetiredEntry
	closed         bool
}

// NewVideoTexture creates a [VideoTexture] reading from source on dev, scoped to cx.
//
// Pass a live [*core.Scope] (or nil for standalone/headless usage released via [VideoTexture.Close]).
// A disposed cx or nil source returns an error wrapping [ErrInvalidVideoTexture]; a nil or lost
// device returns [gpu.ErrDeviceLost].
func NewVideoTexture(cx *core.Scope, dev *gpu.Device, source VideoFrameSource, opts VideoTextureOptions) (*VideoTexture, error) {
	if err := opts.Validate(); err != nil {
		return nil, err
	}
	if cx != nil && cx.Disposed() {
		return nil, fmt.Errorf("%w: owning scope is disposed", ErrInvalidVideoTexture)
	}
	if source == nil {
		return nil, fmt.Errorf("%w: nil video frame source", ErrInvalidVideoTexture)
	}
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	label := opts.Label
	if label == "" {
		label = "render3d.video_texture"
	}
	rate := opts.PlaybackRate
	if rate == 0 {
		rate = 1.0
	}
	outFmt := gpu.FormatRGBA8Unorm
	if opts.SRGB {
		outFmt = gpu.FormatRGBA8UnormSRGB
	}
	align := uint64(dev.Limits().MinUniformBufferAlignment)
	if align < 256 {
		align = 256
	}
	state := VideoStateStopped
	if opts.AutoPlay {
		state = VideoStatePlaying
	}
	vt := &VideoTexture{
		cx:           cx,
		baseScope:    childScope(cx),
		dev:          dev,
		devEpoch:     dev.Epoch(),
		source:       source,
		label:        label,
		srgb:         opts.SRGB,
		mipmaps:      opts.Mipmaps,
		maxMips:      opts.MaxMipLevels,
		retained:     opts.Retained,
		outFormat:    outFmt,
		align:        align,
		state:        state,
		loop:         opts.Loop,
		playbackRate: rate,
	}
	if cx != nil {
		cx.Cleanup(func() {
			_ = vt.Close()
		})
	}
	return vt, nil
}

// Play starts or resumes video playback. If playback previously stopped at the end of a
// finite-duration non-looping stream, Play restarts from 0.
func (v *VideoTexture) Play() {
	if !v.Valid() {
		return
	}
	if v.state == VideoStateStopped {
		if dur := v.Duration(); dur > 0 && v.currentTime >= dur {
			v.currentTime = 0
			_ = v.source.Seek(0)
		}
	}
	v.state = VideoStatePlaying
}

// Pause pauses playback at the current timestamp. Subsequent Update/UpdatePass calls perform
// zero GPU uploads until resumed or sought.
func (v *VideoTexture) Pause() {
	if !v.Valid() {
		return
	}
	if v.state == VideoStatePlaying {
		v.state = VideoStatePaused
	}
}

// Stop stops playback, resets CurrentTime to 0, and seeks the underlying source to 0.
func (v *VideoTexture) Stop() {
	if !v.Valid() {
		return
	}
	v.state = VideoStateStopped
	v.currentTime = 0
	v.seekPending = false
	_ = v.source.Seek(0)
}

// Seek repositions playback to t (clamped to [0, Duration()] for finite streams) and marks the
// next Update/UpdatePass to present the sought frame even while paused.
func (v *VideoTexture) Seek(t time.Duration) error {
	if err := v.checkValid(); err != nil {
		return err
	}
	if t < 0 {
		t = 0
	}
	if dur := v.Duration(); dur > 0 && t > dur {
		t = dur
	}
	if err := v.source.Seek(t); err != nil {
		return err
	}
	v.currentTime = t
	v.seekPending = true
	return nil
}

// SetLoop enables or disables automatic wrap-around when playback reaches Duration().
func (v *VideoTexture) SetLoop(loop bool) {
	if v == nil || v.closed {
		return
	}
	v.loop = loop
}

// Loop reports whether playback loops automatically at Duration().
func (v *VideoTexture) Loop() bool {
	if v == nil {
		return false
	}
	return v.loop
}

// SetPlaybackRate updates the playback speed multiplier. Non-positive, NaN, or infinite values
// return an error wrapping [ErrInvalidVideoTexture] without modifying the current rate.
func (v *VideoTexture) SetPlaybackRate(rate float64) error {
	if err := v.checkValid(); err != nil {
		return err
	}
	if math.IsNaN(rate) || math.IsInf(rate, 0) || rate <= 0 {
		return fmt.Errorf("%w: playback rate %v must be finite and positive", ErrInvalidVideoTexture, rate)
	}
	v.playbackRate = rate
	return nil
}

// PlaybackRate returns the current playback speed multiplier, or 0 for a nil receiver.
func (v *VideoTexture) PlaybackRate() float64 {
	if v == nil {
		return 0
	}
	return v.playbackRate
}

// State returns the current [VideoPlaybackState].
func (v *VideoTexture) State() VideoPlaybackState {
	if v == nil {
		return VideoStateStopped
	}
	return v.state
}

// CurrentTime returns the current playback clock timestamp.
func (v *VideoTexture) CurrentTime() time.Duration {
	if v == nil {
		return 0
	}
	return v.currentTime
}

// Duration returns the underlying source's reported duration (clamped to >= 0), or 0 for live streams.
func (v *VideoTexture) Duration() time.Duration {
	if v == nil || v.source == nil {
		return 0
	}
	d := v.source.Duration()
	if d < 0 {
		return 0
	}
	return d
}

// UploadedFrames returns the total number of frames uploaded or switched onto the GPU.
func (v *VideoTexture) UploadedFrames() uint64 {
	if v == nil {
		return 0
	}
	return v.uploadedFrames
}

// LastPTS returns the presentation timestamp of the most recently uploaded frame.
func (v *VideoTexture) LastPTS() time.Duration {
	if v == nil {
		return 0
	}
	return v.lastPTS
}

// LastSequence returns the revision sequence number of the most recently uploaded frame.
func (v *VideoTexture) LastSequence() uint64 {
	if v == nil {
		return 0
	}
	return v.lastSeq
}

// Generation increments whenever [VideoTexture.Texture] switches to a new [*GPUTexture] handle
// (such as on the first frame, after a resolution change, or when switching external textures).
// Steady-state RGBA8 and YUV streaming at a fixed resolution keeps Generation constant so
// material bind groups do not need to be rebuilt each frame.
func (v *VideoTexture) Generation() uint64 {
	if v == nil {
		return 0
	}
	return v.generation
}

// Width returns the width in texels of the currently presented video frame, or 0 before the first frame or after Close.
func (v *VideoTexture) Width() uint32 {
	if v == nil || v.closed || !v.hasFrame {
		return 0
	}
	return v.lastWidth
}

// Height returns the height in texels of the currently presented video frame, or 0 before the first frame or after Close.
func (v *VideoTexture) Height() uint32 {
	if v == nil || v.closed || !v.hasFrame {
		return 0
	}
	return v.lastHeight
}

// HasFrame reports whether at least one valid video frame has been presented to [VideoTexture.Texture].
func (v *VideoTexture) HasFrame() bool {
	return v != nil && v.hasFrame && v.activeTex.Valid()
}

// Texture returns the bindable [*GPUTexture] holding the latest presented frame, or nil before
// the first frame or after [VideoTexture.Close]. The returned handle is owned/managed by v;
// callers must not call Close on it directly and should rebind materials whenever [VideoTexture.Generation] changes.
func (v *VideoTexture) Texture() *GPUTexture {
	if v == nil || v.closed {
		return nil
	}
	if !v.activeTex.Valid() {
		return nil
	}
	return v.activeTex
}

// Valid reports whether v is open, belongs to a live device, and its owning scope (if any) is live.
func (v *VideoTexture) Valid() bool {
	if v == nil || v.closed || v.dev == nil || v.dev.IsLost() || v.dev.Epoch() != v.devEpoch {
		return false
	}
	if v.cx != nil && v.cx.Disposed() {
		return false
	}
	return true
}

// SetDevice updates the device handle used by v after GPU device loss and restore in OnReady.
// When dev or its epoch changes, non-retained staging planes, bind groups, external texture
// wrappers, and frame deduplication state are reset so retained converter pipelines and output
// textures recover cleanly and the next Update/UpdatePass re-uploads the current frame.
func (v *VideoTexture) SetDevice(dev *gpu.Device) {
	if v == nil || v.closed || dev == nil || dev.IsLost() {
		return
	}
	if v.dev == dev && v.devEpoch == dev.Epoch() {
		return
	}
	keepRetained := v.retained && (v.dev == dev || v.dev == nil || v.dev.IsLost())

	v.lastPassTarget = nil
	v.passWroteOwned = false
	_ = v.flushRetired()
	v.retireExternalState()
	if keepRetained && v.frameRes.ownedTex != nil && v.frameRes.ownedTex.Valid() {
		_ = v.frameRes.releaseStaging()
	} else {
		v.retireFrameResources()
	}
	_ = v.flushRetired()

	align := uint64(dev.Limits().MinUniformBufferAlignment)
	if align < 256 {
		align = 256
	}
	if v.yuvParamBuf != nil && (!keepRetained || !v.yuvParamBuf.Valid() || align != v.align) {
		v.baseTracked.release()
		_ = v.yuvParamBuf.Close()
		v.yuvParamBuf = nil
	}
	if v.nv12Pipe != nil && (!keepRetained || !v.nv12Pipe.Valid()) {
		_ = v.nv12Pipe.Close()
		v.nv12Pipe = nil
	}
	if v.i420Pipe != nil && (!keepRetained || !v.i420Pipe.Valid()) {
		_ = v.i420Pipe.Close()
		v.i420Pipe = nil
	}
	if v.nv12Layout != nil && (!keepRetained || !v.nv12Layout.Valid()) {
		_ = v.nv12Layout.Close()
		v.nv12Layout = nil
	}
	if v.i420Layout != nil && (!keepRetained || !v.i420Layout.Valid()) {
		_ = v.i420Layout.Close()
		v.i420Layout = nil
	}
	if v.yuvSampler != nil && (!keepRetained || !v.yuvSampler.Valid()) {
		_ = v.yuvSampler.Close()
		v.yuvSampler = nil
	}

	v.dev = dev
	v.devEpoch = dev.Epoch()
	v.align = align
	v.hasFrame = false
	v.lastSeq = 0
	v.lastPTS = 0
	if !v.frameRes.ownedTex.Valid() {
		v.activeTex = nil
	}
}

// BeginFrame releases GPU resources and external-frame handles retired during earlier
// [VideoTexture.UpdatePass] resizes, same-target uploads, or external texture switches, and
// resets per-pass write isolation. Call it once per frame before recording passes when using
// [VideoTexture.UpdatePass].
func (v *VideoTexture) BeginFrame() {
	if v == nil || v.closed {
		return
	}
	v.lastPassTarget = nil
	v.passWroteOwned = false
	_ = v.flushRetired()
}

// Update advances playback by dt and uploads or converts any newly arrived frame outside an
// active [gpu.Frame] / [gpu.Encoder].
//
// When YUV conversion or GPU mipmap fallback requires a render pass, Update opens and submits
// a standalone [gpu.Encoder] via dev.Submit. Do NOT call Update between [gpu.Device.BeginFrame]
// and [gpu.Device.EndFrame] (such as inside a gpu.View OnFrame callback); use [VideoTexture.UpdatePass]
// instead. Returns (true, nil) only when a new frame was uploaded or switched.
func (v *VideoTexture) Update(dt time.Duration) (bool, error) {
	if err := v.checkValid(); err != nil {
		return false, err
	}
	v.lastPassTarget = nil
	v.passWroteOwned = false
	_ = v.flushRetired()
	return v.updateInternal(nil, dt)
}

// UpdatePass advances playback by dt and records any needed YUV-to-RGB conversion and GPU mipmap
// generation passes directly onto target (a [*gpu.Frame] or [*gpu.Encoder]) without calling
// dev.Submit, making it safe inside live gpu.View OnFrame callbacks on every GPU backend.
//
// Returns (true, nil) only when a new frame was uploaded or switched.
func (v *VideoTexture) UpdatePass(target RenderPassTarget, dt time.Duration) (bool, error) {
	if err := v.checkValid(); err != nil {
		return false, err
	}
	if isNilPassTarget(target) {
		return false, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: nil render pass target"}
	}
	// Auto-flush retired resources and reset per-pass write tracking only when advancing between
	// two distinct *gpu.Frame values (at most one *gpu.Frame can be active at a time). Distinct
	// *gpu.Encoder targets may be batched into one dev.Submit(cb1, cb2), so their retired
	// resources remain alive until BeginFrame(), Update(), or Close().
	if prevFrame, okPrev := v.lastPassTarget.(*gpu.Frame); okPrev {
		if nextFrame, okNext := target.(*gpu.Frame); okNext && prevFrame != nextFrame {
			_ = v.flushRetired()
			v.passWroteOwned = false
		}
	}
	v.lastPassTarget = target
	return v.updateInternal(target, dt)
}

func (v *VideoTexture) checkValid() error {
	if v == nil || v.closed {
		return fmt.Errorf("%w: video texture is nil or closed", ErrInvalidVideoTexture)
	}
	if v.cx != nil && v.cx.Disposed() {
		return fmt.Errorf("%w: owning scope is disposed", ErrInvalidVideoTexture)
	}
	if v.dev == nil || v.dev.IsLost() || v.dev.Epoch() != v.devEpoch {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: device is nil, lost, or recreated"}
	}
	return nil
}

func scaleDuration(dt time.Duration, rate float64) time.Duration {
	if dt <= 0 || rate <= 0 || math.IsNaN(rate) || math.IsInf(rate, 0) {
		return 0
	}
	scaled := float64(dt) * rate
	if math.IsNaN(scaled) || math.IsInf(scaled, 0) || scaled >= float64(math.MaxInt64) {
		return time.Duration(math.MaxInt64)
	}
	return time.Duration(scaled)
}

func (v *VideoTexture) updateInternal(target RenderPassTarget, dt time.Duration) (bool, error) {
	stopAtEOF := false
	switch v.state {
	case VideoStateStopped:
		if !v.seekPending {
			return false, nil
		}
	case VideoStatePaused:
		if !v.seekPending {
			return false, nil
		}
	case VideoStatePlaying:
		v.seekPending = false
		delta := scaleDuration(dt, v.playbackRate)
		if delta > 0 {
			if delta > math.MaxInt64-v.currentTime {
				v.currentTime = math.MaxInt64
			} else {
				v.currentTime += delta
			}
			if dur := v.Duration(); dur > 0 && v.currentTime >= dur {
				if v.loop {
					v.currentTime %= dur
					if err := v.source.Seek(v.currentTime); err != nil {
						return false, err
					}
				} else {
					v.currentTime = dur
					stopAtEOF = true
				}
			}
		}
	}

	frame, ok, err := v.source.AcquireFrame(v.currentTime)
	if err != nil {
		v.seekPending = false
		return false, err
	}
	if stopAtEOF {
		v.state = VideoStateStopped
	}
	if !ok {
		return false, nil
	}
	v.seekPending = false

	// Normalize external dimensions when omitted by the caller.
	if frame.Format == VideoFrameExternal && frame.External != nil && frame.External.Valid() {
		td := frame.External.Desc()
		if frame.Width == 0 {
			frame.Width = td.Width
		}
		if frame.Height == 0 {
			frame.Height = td.Height
		}
	}

	if err := frame.Validate(); err != nil {
		releaseFrameIfNeeded(frame)
		return false, err
	}

	if v.isDuplicateFrame(frame) {
		// Never release the exact external texture currently displayed by v; promote ownership if requested.
		if frame.Format == VideoFrameExternal {
			if frame.ExternalOwned {
				if frame.External == v.extTex {
					v.extYOwned = true
				}
				if frame.ExternalUV != nil && frame.ExternalUV == v.extUVTex {
					v.extUVOwned = true
				}
			}
		} else {
			releaseFrameIfNeeded(frame)
		}
		return false, nil
	}

	if err := v.applyFrame(target, frame); err != nil {
		return false, err
	}

	v.hasFrame = true
	v.uploadedFrames++
	v.lastPTS = frame.PTS
	v.lastSeq = frame.Sequence
	v.lastFormat = frame.Format
	v.lastColorSpace = frame.ColorSpace
	v.lastColorRange = frame.ColorRange
	v.lastWidth = frame.Width
	v.lastHeight = frame.Height

	// Outside an active pass, immediately reclaim any resources retired by this update.
	if target == nil {
		_ = v.flushRetired()
	}
	return true, nil
}

func releaseFrameIfNeeded(frame VideoFrame) {
	if frame.Release != nil {
		frame.Release()
	}
}

func (v *VideoTexture) isDuplicateFrame(frame VideoFrame) bool {
	if !v.hasFrame {
		return false
	}
	if frame.Format != v.lastFormat || frame.Width != v.lastWidth || frame.Height != v.lastHeight {
		return false
	}
	if frame.ColorSpace != v.lastColorSpace || frame.ColorRange != v.lastColorRange {
		return false
	}
	if frame.Format == VideoFrameExternal {
		if frame.External != v.extTex || frame.ExternalUV != v.extUVTex {
			return false
		}
	}
	if frame.Sequence != 0 {
		return v.lastSeq == frame.Sequence
	}
	return v.lastSeq == 0 && frame.PTS == v.lastPTS
}

func (v *VideoTexture) applyFrame(target RenderPassTarget, frame VideoFrame) error {
	switch frame.Format {
	case VideoFrameRGBA8:
		defer releaseFrameIfNeeded(frame)
		return v.applyRGBA8(target, frame)
	case VideoFrameNV12:
		defer releaseFrameIfNeeded(frame)
		return v.applyNV12(target, frame)
	case VideoFrameI420:
		defer releaseFrameIfNeeded(frame)
		return v.applyI420(target, frame)
	case VideoFrameExternal:
		if frame.ExternalUV != nil {
			return v.applyExternalNV12(target, frame)
		}
		return v.applyExternalSingle(target, frame)
	default:
		releaseFrameIfNeeded(frame)
		return fmt.Errorf("%w: unsupported video frame format %d", ErrInvalidVideoTexture, frame.Format)
	}
}

func (v *VideoTexture) prepareFrameResources(w, h uint32, forceFresh bool) (res *videoFrameResources, fresh bool, err error) {
	if !forceFresh && v.frameRes.ownedTex != nil && v.frameRes.ownedTex.Valid() &&
		v.frameRes.ownedTex.width == w && v.frameRes.ownedTex.height == h && v.frameRes.ownedTex.format == v.outFormat {
		return &v.frameRes, false, nil
	}
	mipLevels := uint32(1)
	if v.mipmaps {
		mipLevels = gpu.MaxMipLevels(w, h)
		if v.maxMips > 0 && v.maxMips < mipLevels {
			mipLevels = v.maxMips
		}
	}
	nextScope := childScope(v.cx)
	tex, err := v.dev.CreateTexture(nextScope, gpu.TextureDesc{
		Label:     v.label,
		Dimension: gpu.Dim2D,
		Width:     w,
		Height:    h,
		MipLevels: mipLevels,
		Format:    v.outFormat,
		Usage:     gpu.TextureSampled | gpu.TextureCopyDst | gpu.TextureRenderAttachment,
		Retained:  v.retained,
	})
	if err != nil {
		disposeScope(nextScope)
		return nil, false, err
	}
	gt := &GPUTexture{
		tex:        tex,
		cx:         nextScope,
		width:      w,
		height:     h,
		mipLevels:  mipLevels,
		layers:     1,
		format:     v.outFormat,
		label:      v.label,
		gpuMipmaps: v.mipmaps && mipLevels > 1,
		retained:   v.retained,
	}
	gt.trackID = trackGPUResource(nextScope, GPUResource{
		Label:  v.label,
		Kind:   GPUResourceTexture,
		Bytes:  gt.ByteSize(),
		Format: v.outFormat.String(),
		Owner:  videoTextureResourceOwner,
	})
	return &videoFrameResources{
		scope:    nextScope,
		ownedTex: gt,
	}, true, nil
}

func (v *VideoTexture) commitFrameResources(res *videoFrameResources, fresh bool) {
	if fresh {
		v.retireFrameResources()
		v.frameRes = *res
	}
	if fresh || v.activeTex != v.frameRes.ownedTex {
		v.activeTex = v.frameRes.ownedTex
		v.generation++
	}
}

func (v *VideoTexture) applyRGBA8(target RenderPassTarget, frame VideoFrame) error {
	forceFresh := target != nil && v.passWroteOwned
	res, fresh, err := v.prepareFrameResources(frame.Width, frame.Height, forceFresh)
	if err != nil {
		return err
	}
	buf := PixelBuffer{
		Width:  int(frame.Width),
		Height: int(frame.Height),
		Stride: frame.Stride,
		Format: gpu.FormatRGBA8Unorm,
		Pixels: frame.Data,
	}
	if target != nil {
		if err := res.ownedTex.UpdateRegionPass(v.dev, target, 0, 0, buf); err != nil {
			if fresh {
				_ = res.release()
			}
			return err
		}
	} else {
		if err := res.ownedTex.UpdateRegion(v.dev, 0, 0, buf); err != nil {
			if fresh {
				_ = res.release()
			}
			return err
		}
	}
	v.commitFrameResources(res, fresh)
	v.retireExternalState()
	if target != nil {
		v.passWroteOwned = true
	}
	return nil
}

func (v *VideoTexture) applyNV12(target RenderPassTarget, frame VideoFrame) error {
	if err := v.ensureYUVBase(true, false); err != nil {
		return err
	}
	forceFresh := target != nil && v.passWroteOwned
	res, fresh, err := v.prepareFrameResources(frame.Width, frame.Height, forceFresh)
	if err != nil {
		return err
	}
	if err := v.ensureNV12Staging(res, frame.Width, frame.Height); err != nil {
		if fresh {
			_ = res.release()
		}
		return err
	}

	yStride := frame.Stride
	if yStride == 0 {
		yStride = int(frame.Width)
	}
	v.dev.WriteTextureRegion(gpu.TextureWrite{
		Texture: res.yPlane,
		Width:   frame.Width,
		Height:  frame.Height,
	}, frame.Data, gpu.DataLayout{
		BytesPerRow:  uint32(yStride),
		RowsPerImage: frame.Height,
	})

	cw, ch := chroma420Size(frame.Width, frame.Height)
	uvStride := frame.UVStride
	if uvStride == 0 {
		uvStride = int(cw) * 2
	}
	v.dev.WriteTextureRegion(gpu.TextureWrite{
		Texture: res.uvPlane,
		Width:   cw,
		Height:  ch,
	}, frame.UV, gpu.DataLayout{
		BytesPerRow:  uint32(uvStride),
		RowsPerImage: ch,
	})

	if err := v.recordYUVConvert(target, res.ownedTex, v.nv12Pipe, res.nv12BG, frame.ColorSpace, frame.ColorRange); err != nil {
		if fresh {
			_ = res.release()
		}
		return err
	}
	v.commitFrameResources(res, fresh)
	v.retireExternalState()
	if target != nil {
		v.passWroteOwned = true
	}
	return nil
}

func (v *VideoTexture) applyI420(target RenderPassTarget, frame VideoFrame) error {
	if err := v.ensureYUVBase(false, true); err != nil {
		return err
	}
	forceFresh := target != nil && v.passWroteOwned
	res, fresh, err := v.prepareFrameResources(frame.Width, frame.Height, forceFresh)
	if err != nil {
		return err
	}
	if err := v.ensureI420Staging(res, frame.Width, frame.Height); err != nil {
		if fresh {
			_ = res.release()
		}
		return err
	}

	yStride := frame.Stride
	if yStride == 0 {
		yStride = int(frame.Width)
	}
	v.dev.WriteTextureRegion(gpu.TextureWrite{
		Texture: res.yPlane,
		Width:   frame.Width,
		Height:  frame.Height,
	}, frame.Data, gpu.DataLayout{
		BytesPerRow:  uint32(yStride),
		RowsPerImage: frame.Height,
	})

	cw, ch := chroma420Size(frame.Width, frame.Height)
	uStride := frame.UStride
	if uStride == 0 {
		uStride = int(cw)
	}
	v.dev.WriteTextureRegion(gpu.TextureWrite{
		Texture: res.uPlane,
		Width:   cw,
		Height:  ch,
	}, frame.U, gpu.DataLayout{
		BytesPerRow:  uint32(uStride),
		RowsPerImage: ch,
	})

	vStride := frame.VStride
	if vStride == 0 {
		vStride = int(cw)
	}
	v.dev.WriteTextureRegion(gpu.TextureWrite{
		Texture: res.vPlane,
		Width:   cw,
		Height:  ch,
	}, frame.V, gpu.DataLayout{
		BytesPerRow:  uint32(vStride),
		RowsPerImage: ch,
	})

	if err := v.recordYUVConvert(target, res.ownedTex, v.i420Pipe, res.i420BG, frame.ColorSpace, frame.ColorRange); err != nil {
		if fresh {
			_ = res.release()
		}
		return err
	}
	v.commitFrameResources(res, fresh)
	v.retireExternalState()
	if target != nil {
		v.passWroteOwned = true
	}
	return nil
}

func (v *VideoTexture) mergeExternalOwnership(nextY, nextUV *gpu.Texture, frameOwned bool) (yOwned, uvOwned bool) {
	yOwned = frameOwned
	uvOwned = frameOwned && nextUV != nil
	if v.extYOwned && v.extTex != nil {
		if v.extTex == nextY {
			yOwned = true
		}
		if nextUV != nil && v.extTex == nextUV {
			uvOwned = true
		}
	}
	if v.extUVOwned && v.extUVTex != nil {
		if v.extUVTex == nextY {
			yOwned = true
		}
		if nextUV != nil && v.extUVTex == nextUV {
			uvOwned = true
		}
	}
	return yOwned, uvOwned
}

func (v *VideoTexture) applyExternalSingle(_ RenderPassTarget, frame VideoFrame) error {
	sameHandle := v.extWrap != nil && v.extTex == frame.External && v.extUVTex == nil && v.extWrap.Valid()
	var wrapped *GPUTexture
	if sameHandle {
		wrapped = v.extWrap
	} else {
		var err error
		wrapped, err = WrapGPUTexture(frame.External)
		if err != nil {
			releaseFrameIfNeeded(frame)
			return fmt.Errorf("%w: %v", ErrInvalidVideoTexture, err)
		}
	}
	nextYOwned, _ := v.mergeExternalOwnership(frame.External, nil, frame.ExternalOwned)

	// Retire any previously owned frame textures/staging planes since external mode is zero-copy.
	v.retireFrameResources()
	if sameHandle {
		if v.extRelease != nil {
			v.retired = append(v.retired, videoRetiredEntry{extRelease: v.extRelease})
		}
	} else {
		v.retireExternalStateExcept(frame.External, nil)
	}

	v.extWrap = wrapped
	v.extTex = frame.External
	v.extUVTex = nil
	v.extYOwned = nextYOwned
	v.extUVOwned = false
	v.extRelease = frame.Release
	if !sameHandle || v.activeTex != wrapped {
		v.activeTex = wrapped
		v.generation++
	}
	return nil
}

func (v *VideoTexture) applyExternalNV12(target RenderPassTarget, frame VideoFrame) error {
	if err := v.ensureYUVBase(true, false); err != nil {
		releaseFrameIfNeeded(frame)
		return err
	}
	forceFresh := target != nil && v.passWroteOwned
	res, fresh, err := v.prepareFrameResources(frame.Width, frame.Height, forceFresh)
	if err != nil {
		releaseFrameIfNeeded(frame)
		return err
	}
	bg, bgScope, bgFresh, err := v.prepareExternalNV12BindGroup(frame.External, frame.ExternalUV)
	if err != nil {
		if fresh {
			_ = res.release()
		}
		releaseFrameIfNeeded(frame)
		return err
	}
	if err := v.recordYUVConvert(target, res.ownedTex, v.nv12Pipe, bg, frame.ColorSpace, frame.ColorRange); err != nil {
		if bgFresh {
			_ = bg.Close()
			disposeScope(bgScope)
		}
		if fresh {
			_ = res.release()
		}
		releaseFrameIfNeeded(frame)
		return err
	}
	nextYOwned, nextUVOwned := v.mergeExternalOwnership(frame.External, frame.ExternalUV, frame.ExternalOwned)
	// Swap external lifetime tracking and bind group only after the conversion pass is recorded.
	v.commitFrameResources(res, fresh)
	if bgFresh {
		if v.extBG != nil || v.extBGScope != nil {
			v.retired = append(v.retired, videoRetiredEntry{
				scope: v.extBGScope,
				extBG: v.extBG,
			})
		}
		v.extBGScope = bgScope
		v.extBG = bg
		v.extBGY = frame.External
		v.extBGUV = frame.ExternalUV
	}
	v.retireExternalHandlesExcept(frame.External, frame.ExternalUV)
	v.extTex = frame.External
	v.extUVTex = frame.ExternalUV
	v.extYOwned = nextYOwned
	v.extUVOwned = nextUVOwned
	v.extRelease = frame.Release
	if target != nil {
		v.passWroteOwned = true
	}
	return nil
}

func (v *VideoTexture) prepareExternalNV12BindGroup(yTex, uvTex *gpu.Texture) (bg *gpu.BindGroup, scope *core.Scope, fresh bool, err error) {
	if v.extBG != nil && v.extBG.Valid() && v.extBGY == yTex && v.extBGUV == uvTex {
		return v.extBG, v.extBGScope, false, nil
	}
	nextScope := childScope(v.cx)
	bg, err = v.dev.CreateBindGroupDesc(nextScope, gpu.BindGroupDesc{
		Label:  v.label + ".ext_nv12.bg",
		Layout: v.nv12Layout,
		Entries: []gpu.BindGroupEntry{
			{Binding: 0, Buffer: v.yuvParamBuf, Size: videoYUVUniformSize},
			{Binding: 1, Texture: yTex},
			{Binding: 2, Texture: uvTex},
			{Binding: 3, Sampler: v.yuvSampler},
		},
	})
	if err != nil {
		disposeScope(nextScope)
		return nil, nil, false, err
	}
	return bg, nextScope, true, nil
}

func (v *VideoTexture) ensureYUVBase(needNV12, needI420 bool) error {
	var err error
	if v.yuvSampler == nil || !v.yuvSampler.Valid() {
		v.yuvSampler, err = v.dev.CreateSampler(v.baseScope, gpu.SamplerDesc{
			Label:        v.label + ".yuv.sampler",
			MinFilter:    gpu.FilterLinear,
			MagFilter:    gpu.FilterLinear,
			MipmapFilter: gpu.FilterNearest,
			AddressU:     gpu.AddressClampToEdge,
			AddressV:     gpu.AddressClampToEdge,
			AddressW:     gpu.AddressClampToEdge,
			Retained:     v.retained,
		})
		if err != nil {
			return err
		}
	}
	if v.yuvParamBuf == nil || !v.yuvParamBuf.Valid() {
		data := buildVideoYUVPresetBufferData(v.align)
		v.yuvParamBuf, err = v.dev.CreateBuffer(v.baseScope, gpu.BufferDesc{
			Label:    v.label + ".yuv.params",
			Size:     uint64(len(data)),
			Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
			Data:     data,
			Retained: v.retained,
		})
		if err != nil {
			return err
		}
		v.baseTracked.add(v.baseScope, GPUResource{
			Label: v.label + ".yuv.params",
			Kind:  GPUResourceBuffer,
			Bytes: uint64(len(data)),
			Owner: videoTextureResourceOwner,
		})
	}
	if needNV12 && (v.nv12Pipe == nil || !v.nv12Pipe.Valid()) {
		if v.nv12Layout == nil || !v.nv12Layout.Valid() {
			v.nv12Layout, err = v.dev.CreateBindGroupLayoutDesc(v.baseScope, gpu.BindGroupLayoutDesc{
				Label: v.label + ".nv12.layout",
				Entries: []gpu.BindGroupLayoutEntry{
					{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingUniform, HasDynamicOffset: true},
					{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
					{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
					{Binding: 3, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
				},
				Retained: v.retained,
			})
			if err != nil {
				return err
			}
		}
		mod, err := compileCachedWGSL(VideoYUVNV12WGSL)
		if err != nil {
			return err
		}
		v.nv12Pipe, err = v.dev.CreatePipeline(v.baseScope, gpu.PipelineDesc{
			Label:     v.label + ".nv12.pipe",
			Layouts:   []*gpu.BindGroupLayout{v.nv12Layout},
			Vertex:    gpu.ShaderStage{Module: mod, EntryPoint: "vs_video_yuv"},
			Fragment:  gpu.ShaderStage{Module: mod, EntryPoint: "fs_video_nv12"},
			Primitive: gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: gpu.CullNone},
			Targets:   []gpu.ColorTargetState{{Format: v.outFormat, WriteMask: gpu.ColorWriteAll}},
			Retained:  v.retained,
		})
		if err != nil {
			return err
		}
	}
	if needI420 && (v.i420Pipe == nil || !v.i420Pipe.Valid()) {
		if v.i420Layout == nil || !v.i420Layout.Valid() {
			v.i420Layout, err = v.dev.CreateBindGroupLayoutDesc(v.baseScope, gpu.BindGroupLayoutDesc{
				Label: v.label + ".i420.layout",
				Entries: []gpu.BindGroupLayoutEntry{
					{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingUniform, HasDynamicOffset: true},
					{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
					{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
					{Binding: 3, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
					{Binding: 4, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
				},
				Retained: v.retained,
			})
			if err != nil {
				return err
			}
		}
		mod, err := compileCachedWGSL(VideoYUVI420WGSL)
		if err != nil {
			return err
		}
		v.i420Pipe, err = v.dev.CreatePipeline(v.baseScope, gpu.PipelineDesc{
			Label:     v.label + ".i420.pipe",
			Layouts:   []*gpu.BindGroupLayout{v.i420Layout},
			Vertex:    gpu.ShaderStage{Module: mod, EntryPoint: "vs_video_yuv"},
			Fragment:  gpu.ShaderStage{Module: mod, EntryPoint: "fs_video_i420"},
			Primitive: gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: gpu.CullNone},
			Targets:   []gpu.ColorTargetState{{Format: v.outFormat, WriteMask: gpu.ColorWriteAll}},
			Retained:  v.retained,
		})
		if err != nil {
			return err
		}
	}
	return nil
}

func (v *VideoTexture) ensureYPlane(res *videoFrameResources, w, h uint32) error {
	if res.yPlane != nil && res.yPlane.Valid() {
		return nil
	}
	tex, err := v.dev.CreateTexture(res.scope, gpu.TextureDesc{
		Label:     v.label + ".y",
		Dimension: gpu.Dim2D,
		Width:     w,
		Height:    h,
		MipLevels: 1,
		Format:    gpu.FormatR8Unorm,
		Usage:     gpu.TextureSampled | gpu.TextureCopyDst,
	})
	if err != nil {
		return err
	}
	res.yPlane = tex
	res.tracked.add(res.scope, GPUResource{
		Label:  v.label + ".y",
		Kind:   GPUResourceTexture,
		Bytes:  gpu.FormatR8Unorm.ByteSize(w, h),
		Format: gpu.FormatR8Unorm.String(),
		Owner:  videoTextureResourceOwner,
	})
	return nil
}

func (v *VideoTexture) ensureNV12Staging(res *videoFrameResources, w, h uint32) error {
	if err := v.ensureYPlane(res, w, h); err != nil {
		return err
	}
	cw, ch := chroma420Size(w, h)
	if res.uvPlane == nil || !res.uvPlane.Valid() {
		tex, err := v.dev.CreateTexture(res.scope, gpu.TextureDesc{
			Label:     v.label + ".uv",
			Dimension: gpu.Dim2D,
			Width:     cw,
			Height:    ch,
			MipLevels: 1,
			Format:    gpu.FormatRG8Unorm,
			Usage:     gpu.TextureSampled | gpu.TextureCopyDst,
		})
		if err != nil {
			return err
		}
		res.uvPlane = tex
		res.tracked.add(res.scope, GPUResource{
			Label:  v.label + ".uv",
			Kind:   GPUResourceTexture,
			Bytes:  gpu.FormatRG8Unorm.ByteSize(cw, ch),
			Format: gpu.FormatRG8Unorm.String(),
			Owner:  videoTextureResourceOwner,
		})
	}
	if res.nv12BG == nil || !res.nv12BG.Valid() {
		bg, err := v.dev.CreateBindGroupDesc(res.scope, gpu.BindGroupDesc{
			Label:  v.label + ".nv12.bg",
			Layout: v.nv12Layout,
			Entries: []gpu.BindGroupEntry{
				{Binding: 0, Buffer: v.yuvParamBuf, Size: videoYUVUniformSize},
				{Binding: 1, Texture: res.yPlane},
				{Binding: 2, Texture: res.uvPlane},
				{Binding: 3, Sampler: v.yuvSampler},
			},
		})
		if err != nil {
			return err
		}
		res.nv12BG = bg
	}
	return nil
}

func (v *VideoTexture) ensureI420Staging(res *videoFrameResources, w, h uint32) error {
	if err := v.ensureYPlane(res, w, h); err != nil {
		return err
	}
	cw, ch := chroma420Size(w, h)
	if res.uPlane == nil || !res.uPlane.Valid() {
		tex, err := v.dev.CreateTexture(res.scope, gpu.TextureDesc{
			Label:     v.label + ".u",
			Dimension: gpu.Dim2D,
			Width:     cw,
			Height:    ch,
			MipLevels: 1,
			Format:    gpu.FormatR8Unorm,
			Usage:     gpu.TextureSampled | gpu.TextureCopyDst,
		})
		if err != nil {
			return err
		}
		res.uPlane = tex
		res.tracked.add(res.scope, GPUResource{
			Label:  v.label + ".u",
			Kind:   GPUResourceTexture,
			Bytes:  gpu.FormatR8Unorm.ByteSize(cw, ch),
			Format: gpu.FormatR8Unorm.String(),
			Owner:  videoTextureResourceOwner,
		})
	}
	if res.vPlane == nil || !res.vPlane.Valid() {
		tex, err := v.dev.CreateTexture(res.scope, gpu.TextureDesc{
			Label:     v.label + ".v",
			Dimension: gpu.Dim2D,
			Width:     cw,
			Height:    ch,
			MipLevels: 1,
			Format:    gpu.FormatR8Unorm,
			Usage:     gpu.TextureSampled | gpu.TextureCopyDst,
		})
		if err != nil {
			return err
		}
		res.vPlane = tex
		res.tracked.add(res.scope, GPUResource{
			Label:  v.label + ".v",
			Kind:   GPUResourceTexture,
			Bytes:  gpu.FormatR8Unorm.ByteSize(cw, ch),
			Format: gpu.FormatR8Unorm.String(),
			Owner:  videoTextureResourceOwner,
		})
	}
	if res.i420BG == nil || !res.i420BG.Valid() {
		bg, err := v.dev.CreateBindGroupDesc(res.scope, gpu.BindGroupDesc{
			Label:  v.label + ".i420.bg",
			Layout: v.i420Layout,
			Entries: []gpu.BindGroupEntry{
				{Binding: 0, Buffer: v.yuvParamBuf, Size: videoYUVUniformSize},
				{Binding: 1, Texture: res.yPlane},
				{Binding: 2, Texture: res.uPlane},
				{Binding: 3, Texture: res.vPlane},
				{Binding: 4, Sampler: v.yuvSampler},
			},
		})
		if err != nil {
			return err
		}
		res.i420BG = bg
	}
	return nil
}

func (v *VideoTexture) recordYUVConvert(target RenderPassTarget, dstTex *GPUTexture, pipe *gpu.Pipeline, bg *gpu.BindGroup, space VideoColorSpace, rng VideoColorRange) error {
	presetIdx := videoYUVPresetIndex(space, rng, v.outFormat.IsSRGB())
	dynOffset := uint32(uint64(presetIdx) * v.align)

	var standaloneEnc *gpu.Encoder
	passTarget := target
	if passTarget == nil {
		standaloneEnc = v.dev.BeginEncoder()
		passTarget = standaloneEnc
	}

	pass := passTarget.BeginRenderPass(gpu.RenderPassDesc{
		Label: v.label + ".yuv_convert",
		ColorAttachments: []gpu.ColorAttachment{{
			Texture: dstTex.Texture(),
			LoadOp:  gpu.LoadClear,
			StoreOp: gpu.StoreStore,
		}},
	})
	if pass == nil {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: failed to begin YUV conversion render pass"}
	}
	pass.SetPipeline(pipe)
	pass.SetBindGroup(0, bg, dynOffset)
	pass.Draw(3, 0)
	pass.End()

	// Mipmaps MUST be recorded as render passes after the YUV conversion render pass
	// (never dev.GenerateMipmaps, which runs in frame.Ops before frame.Passes).
	if v.mipmaps && dstTex.MipLevels() > 1 {
		if err := dstTex.GenerateMipmapsPass(v.dev, passTarget); err != nil {
			return err
		}
	}

	if standaloneEnc != nil {
		v.dev.Submit(standaloneEnc.Finish())
	}
	return nil
}

func (v *VideoTexture) retireFrameResources() {
	if v.frameRes.empty() {
		return
	}
	v.retired = append(v.retired, v.frameRes.toRetired())
	v.frameRes = videoFrameResources{}
}

func (v *VideoTexture) retireExternalHandlesExcept(keepY, keepUV *gpu.Texture) {
	if v.extWrap != nil {
		_ = v.extWrap.Close()
		v.extWrap = nil
	}
	var closeY, closeUV *gpu.Texture
	if v.extYOwned && v.extTex != nil && v.extTex != keepY && v.extTex != keepUV {
		closeY = v.extTex
	}
	if v.extUVOwned && v.extUVTex != nil && v.extUVTex != keepY && v.extUVTex != keepUV && v.extUVTex != closeY {
		closeUV = v.extUVTex
	}
	if closeY != nil || closeUV != nil || v.extRelease != nil {
		v.retired = append(v.retired, videoRetiredEntry{
			extTex:     closeY,
			extUVTex:   closeUV,
			extYOwned:  closeY != nil,
			extUVOwned: closeUV != nil,
			extRelease: v.extRelease,
		})
	}
	v.extTex = nil
	v.extUVTex = nil
	v.extYOwned = false
	v.extUVOwned = false
	v.extRelease = nil
}

func (v *VideoTexture) retireExternalStateExcept(keepY, keepUV *gpu.Texture) {
	v.retireExternalHandlesExcept(keepY, keepUV)
	if v.extBG != nil || v.extBGScope != nil {
		v.retired = append(v.retired, videoRetiredEntry{
			scope: v.extBGScope,
			extBG: v.extBG,
		})
		v.extBGScope = nil
		v.extBG = nil
		v.extBGY = nil
		v.extBGUV = nil
	}
}

func (v *VideoTexture) retireExternalState() {
	v.retireExternalStateExcept(nil, nil)
}

func (v *VideoTexture) flushRetired() error {
	var first error
	for i := range v.retired {
		if err := v.retired[i].release(); err != nil && first == nil {
			first = err
		}
	}
	v.retired = v.retired[:0]
	return first
}

// Close releases all owned GPU textures, YUV staging planes, conversion pipelines, uniform
// buffers, retired resources, and any [VideoFrame.ExternalOwned] external textures /
// [VideoFrame.Release] hooks. Safe to call on a nil receiver or more than once.
func (v *VideoTexture) Close() error {
	if v == nil || v.closed {
		return nil
	}
	v.closed = true
	v.state = VideoStateStopped
	v.hasFrame = false
	v.lastWidth = 0
	v.lastHeight = 0
	v.activeTex = nil
	v.lastPassTarget = nil
	v.passWroteOwned = false

	var first error
	record := func(err error) {
		if err != nil && first == nil {
			first = err
		}
	}

	v.retireExternalState()
	v.retireFrameResources()
	record(v.flushRetired())

	v.baseTracked.release()
	if v.nv12Pipe != nil {
		record(v.nv12Pipe.Close())
		v.nv12Pipe = nil
	}
	if v.i420Pipe != nil {
		record(v.i420Pipe.Close())
		v.i420Pipe = nil
	}
	if v.nv12Layout != nil {
		record(v.nv12Layout.Close())
		v.nv12Layout = nil
	}
	if v.i420Layout != nil {
		record(v.i420Layout.Close())
		v.i420Layout = nil
	}
	if v.yuvParamBuf != nil {
		record(v.yuvParamBuf.Close())
		v.yuvParamBuf = nil
	}
	if v.yuvSampler != nil {
		record(v.yuvSampler.Close())
		v.yuvSampler = nil
	}
	disposeScope(v.baseScope)
	v.baseScope = nil
	return first
}

// EquirectangularSkyboxPipeline renders any 2D equirectangular [*GPUTexture]—such as a
// 360-degree [VideoTexture]—as a fullscreen background skybox without a vertex buffer or CPU
// cubemap projection. Create it once, bind a 2D texture with [EquirectangularSkyboxPipeline.BindTexture],
// update the camera each frame with [EquirectangularSkyboxPipeline.WriteCamera] or
// [EquirectangularSkyboxPipeline.Write], and record the draw with [EquirectangularSkyboxPipeline.Draw].
type EquirectangularSkyboxPipeline struct {
	cx          *core.Scope
	baseScope   *core.Scope
	dev         *gpu.Device
	devEpoch    uint32
	pipe        *gpu.Pipeline
	layout      *gpu.BindGroupLayout
	uniform     *gpu.Buffer
	sampler     *gpu.Sampler
	trackID     uint64
	boundMaxLOD float32
	scratch     [SkyboxUniformSize]byte
	closed      bool
}

// NewEquirectangularSkyboxPipeline compiles [EquirectangularSkyboxWGSL] (or
// [EquirectangularSkyboxToneMapWGSL] when desc.ToneMap is true) and creates the render pipeline,
// bind group layout, uniform buffer, and seamless horizontal-repeat / vertical-clamp sampler on
// dev, scoped to cx.
func NewEquirectangularSkyboxPipeline(cx *core.Scope, dev *gpu.Device, desc SkyboxPipelineDesc) (*EquirectangularSkyboxPipeline, error) {
	if cx != nil && cx.Disposed() {
		return nil, fmt.Errorf("%w: owning scope is disposed", ErrInvalidVideoTexture)
	}
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	label := desc.Label
	if label == "" {
		label = "render3d.equirect_skybox"
	}
	colorFmt := desc.ColorFormat
	if colorFmt == gpu.FormatUndefined {
		colorFmt = dev.SurfaceFormat()
	}
	mod, err := compileEquirectSkyboxShader(desc.ToneMap, desc.ReversedZ)
	if err != nil {
		return nil, err
	}

	baseScope := childScope(cx)
	p := &EquirectangularSkyboxPipeline{
		cx:        cx,
		baseScope: baseScope,
		dev:       dev,
		devEpoch:  dev.Epoch(),
	}
	fail := func(e error) (*EquirectangularSkyboxPipeline, error) {
		_ = p.Close()
		return nil, e
	}

	initUniform := NewSkyboxUniform(nil)
	var initBytes [SkyboxUniformSize]byte
	p.uniform, err = dev.CreateBuffer(baseScope, gpu.BufferDesc{
		Label:    label + " uniform",
		Size:     SkyboxUniformSize,
		Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
		Data:     initUniform.Encode(initBytes[:]),
		Retained: desc.Retained,
	})
	if err != nil {
		return fail(err)
	}
	p.trackID = trackGPUResource(baseScope, GPUResource{
		Label: label + " uniform",
		Kind:  GPUResourceBuffer,
		Bytes: SkyboxUniformSize,
		Owner: "skybox",
	})
	p.sampler, err = dev.CreateSampler(baseScope, gpu.SamplerDesc{
		Label:        label + " sampler",
		MinFilter:    gpu.FilterLinear,
		MagFilter:    gpu.FilterLinear,
		MipmapFilter: gpu.FilterLinear,
		AddressU:     gpu.AddressRepeat,
		AddressV:     gpu.AddressClampToEdge,
		AddressW:     gpu.AddressClampToEdge,
		Retained:     desc.Retained,
	})
	if err != nil {
		return fail(err)
	}
	p.layout, err = dev.CreateBindGroupLayoutDesc(baseScope, gpu.BindGroupLayoutDesc{
		Label: label + " layout",
		Entries: []gpu.BindGroupLayoutEntry{
			{Binding: 0, Visibility: gpu.StageVertex | gpu.StageFragment, Type: gpu.BindingUniform},
			{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
		},
		Retained: desc.Retained,
	})
	if err != nil {
		return fail(err)
	}
	pDesc := gpu.PipelineDesc{
		Label:       label,
		Vertex:      gpu.ShaderStage{Module: mod, EntryPoint: "vs_equirect_skybox"},
		Fragment:    gpu.ShaderStage{Module: mod, EntryPoint: "fs_equirect_skybox"},
		Layouts:     []*gpu.BindGroupLayout{p.layout},
		Primitive:   gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: gpu.CullNone},
		Targets:     []gpu.ColorTargetState{{Format: colorFmt, WriteMask: gpu.ColorWriteAll}},
		SampleCount: desc.SampleCount,
		Retained:    desc.Retained,
	}
	if desc.DepthFormat != gpu.FormatUndefined {
		pDesc.DepthStencil = DepthStencilEqualState(desc.DepthFormat, false, desc.ReversedZ)
	}
	p.pipe, err = dev.CreatePipeline(baseScope, pDesc)
	if err != nil {
		return fail(err)
	}
	if cx != nil {
		cx.Cleanup(func() {
			_ = p.Close()
		})
	}
	return p, nil
}

// BindTexture creates a [gpu.BindGroup] pairing the pipeline's uniform buffer and equirectangular
// sampler with a 2D [*GPUTexture] (such as [VideoTexture.Texture]).
func (p *EquirectangularSkyboxPipeline) BindTexture(cx *core.Scope, tex *GPUTexture) (*gpu.BindGroup, error) {
	if !p.Valid() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: equirectangular skybox pipeline is not valid"}
	}
	if cx != nil && cx.Disposed() {
		return nil, fmt.Errorf("%w: owning scope is disposed", ErrInvalidVideoTexture)
	}
	if !tex.Valid() {
		return nil, fmt.Errorf("%w: equirectangular skybox texture is nil or closed", ErrInvalidTexture)
	}
	if tex.Texture().Desc().Dimension != gpu.Dim2D {
		return nil, fmt.Errorf("%w: equirectangular skybox requires Dim2D texture", ErrInvalidTexture)
	}
	if mips := tex.MipLevels(); mips > 1 {
		p.boundMaxLOD = float32(mips - 1)
	} else {
		p.boundMaxLOD = 0
	}
	return p.dev.CreateBindGroupDesc(cx, gpu.BindGroupDesc{
		Label:  "render3d.equirect_skybox group",
		Layout: p.layout,
		Entries: []gpu.BindGroupEntry{
			{Binding: 0, Buffer: p.uniform, Size: SkyboxUniformSize},
			{Binding: 1, Texture: tex.Texture()},
			{Binding: 2, Sampler: p.sampler},
		},
	})
}

// SetDevice updates the device handle used by [EquirectangularSkyboxPipeline.Write] and
// [EquirectangularSkyboxPipeline.BindTexture] after a retained pipeline is restored on a new
// device in OnReady.
func (p *EquirectangularSkyboxPipeline) SetDevice(dev *gpu.Device) {
	if p != nil && dev != nil {
		p.dev = dev
		p.devEpoch = dev.Epoch()
	}
}

// Pipeline returns the underlying [gpu.Pipeline].
func (p *EquirectangularSkyboxPipeline) Pipeline() *gpu.Pipeline {
	if p == nil {
		return nil
	}
	return p.pipe
}

// Layout returns the equirectangular skybox [gpu.BindGroupLayout].
func (p *EquirectangularSkyboxPipeline) Layout() *gpu.BindGroupLayout {
	if p == nil {
		return nil
	}
	return p.layout
}

// Write uploads u to the skybox uniform buffer.
func (p *EquirectangularSkyboxPipeline) Write(u SkyboxUniform) {
	if !p.Valid() {
		return
	}
	if u.BackgroundBlurriness > 0 && u.MaxLOD <= 0 && p.boundMaxLOD > 0 {
		u.MaxLOD = p.boundMaxLOD
	}
	p.dev.WriteBuffer(p.uniform, 0, u.Encode(p.scratch[:]))
}

// WriteCamera uploads cam's rotation and projection to the skybox uniform buffer with Exposure = 1 and LOD = 0.
func (p *EquirectangularSkyboxPipeline) WriteCamera(cam *scene3d.Camera) {
	p.Write(NewSkyboxUniform(cam))
}

// Draw binds the equirectangular skybox pipeline and texture bind group and issues the single
// fullscreen-triangle draw (3 vertices, no vertex buffer).
func (p *EquirectangularSkyboxPipeline) Draw(pass *gpu.RenderPass, group *gpu.BindGroup) {
	if pass == nil || !p.Valid() || group == nil || !group.Valid() {
		return
	}
	pushPassDebugGroup(pass, "render3d.equirect_sky")
	defer popPassDebugGroup(pass)
	pass.SetPipeline(p.pipe)
	pass.SetBindGroup(0, group)
	pass.Draw(3, 0)
}

// Valid reports whether the pipeline, layout, uniform buffer, and sampler are open on a live device.
func (p *EquirectangularSkyboxPipeline) Valid() bool {
	if p == nil || p.closed || p.dev == nil || p.dev.IsLost() || p.dev.Epoch() != p.devEpoch {
		return false
	}
	if p.cx != nil && p.cx.Disposed() {
		return false
	}
	return p.pipe.Valid() && p.layout.Valid() && p.uniform.Valid() && p.sampler.Valid()
}

// Close releases the pipeline, layout, uniform buffer, and sampler idempotently.
func (p *EquirectangularSkyboxPipeline) Close() error {
	if p == nil || p.closed {
		return nil
	}
	p.closed = true
	untrackGPUResource(p.trackID)
	p.trackID = 0
	var err error
	if p.pipe != nil {
		err = errors.Join(err, p.pipe.Close())
		p.pipe = nil
	}
	if p.layout != nil {
		err = errors.Join(err, p.layout.Close())
		p.layout = nil
	}
	if p.sampler != nil {
		err = errors.Join(err, p.sampler.Close())
		p.sampler = nil
	}
	if p.uniform != nil {
		err = errors.Join(err, p.uniform.Close())
		p.uniform = nil
	}
	disposeScope(p.baseScope)
	p.baseScope = nil
	return err
}
