// Package qualityview is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package qualityview connects github.com/nsgo-dev/game/pkg/quality to NSGo's
// core environment, canvas sizing/sampling types, and GPU device capabilities
// so headless packages can import pkg/quality without linking nsgo/core or
// nsgo/gpu.
package qualityview

import (
	"runtime"

	"github.com/nsgo-dev/game/pkg/quality"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// DeviceFromEnv returns the quality.Device env describes, with CPUs from
// runtime.NumCPU, or 0 on js/wasm, where it is always 1 and says nothing. It
// leaves GPU nil: a game whose gpu.View gets a device in OnReady uses
// DeviceFromView, and one that gets a device another way sets GPU from
// Device.Capabilities.
func DeviceFromEnv(env *core.Env) quality.Device {
	if env == nil {
		return quality.Device{CPUs: runtime.NumCPU()}
	}
	cpus := runtime.NumCPU()
	if runtime.GOARCH == "wasm" {
		cpus = 0
	}
	ver := env.OSVersion()
	return quality.Device{
		OS:        quality.OS(env.OS()),
		Idiom:     idiomFromCore(env.Idiom()),
		Model:     env.DeviceModel(),
		OSVersion: quality.OSVersion{Major: ver.Major, Minor: ver.Minor},
		CPUs:      cpus,
	}
}

// DeviceFromView returns the quality.Device env describes, with GPU set from
// the capabilities of dev, the device a gpu.View's OnReady callback receives.
// It returns DeviceFromEnv(env) when dev is nil.
func DeviceFromView(env *core.Env, dev *gpu.Device) quality.Device {
	d := DeviceFromEnv(env)
	if dev != nil {
		caps := dev.Capabilities()
		d.GPU = &quality.GPUCapabilities{
			Compute:           caps.Features.Compute,
			CompressedFormats: len(caps.CompressedFormats),
		}
	}
	return d
}

// ScaleSize returns size scaled by p.ResolutionScale, or size unchanged when
// p.ResolutionScale is not a valid scale in (0, 1].
func ScaleSize(p quality.Preset, size core.Size) core.Size {
	if p.ResolutionScale <= 0 || p.ResolutionScale > 1 {
		return size
	}
	return core.Size{
		Width:  size.Width * core.Points(p.ResolutionScale),
		Height: size.Height * core.Points(p.ResolutionScale),
	}
}

// ImageSampling converts a quality.Sampling to NSGo's core.ImageSampling.
func ImageSampling(s quality.Sampling) core.ImageSampling {
	if s == quality.SamplingNearest {
		return core.ImageSamplingNearest
	}
	return core.ImageSamplingSmooth
}

// CanvasSampling returns s's active canvas sampling as a core.ImageSampling, or
// core.ImageSamplingSmooth when s is nil.
func CanvasSampling(s *quality.Selector) core.ImageSampling {
	if s == nil {
		return core.ImageSamplingSmooth
	}
	return ImageSampling(s.CanvasSampling())
}

func idiomFromCore(id core.Idiom) quality.Idiom {
	switch id {
	case core.IdiomPhone:
		return quality.IdiomPhone
	case core.IdiomTablet:
		return quality.IdiomTablet
	case core.IdiomDesktop:
		return quality.IdiomDesktop
	case core.IdiomMac:
		return quality.IdiomMac
	case core.IdiomTV:
		return quality.IdiomTV
	case core.IdiomWatch:
		return quality.IdiomWatch
	default:
		return quality.IdiomAny
	}
}
