package quality

import (
	"strconv"
	"strings"
)

// OS identifies an operating system or runtime platform for quality classification and device rules.
type OS string

const (
	// OSMacOS is macOS.
	OSMacOS OS = "macos"
	// OSIOS is iOS and iPadOS.
	OSIOS OS = "ios"
	// OSAndroid is Android.
	OSAndroid OS = "android"
	// OSWindows is Windows.
	OSWindows OS = "windows"
	// OSLinux is Linux.
	OSLinux OS = "linux"
	// OSWeb is a WebAssembly browser runtime.
	OSWeb OS = "web"
)

// OSVersion is an operating system version; on Android its Major is the API level.
type OSVersion struct {
	Major int
	Minor int
}

// GPUCapabilities summarizes the GPU features Classify considers.
type GPUCapabilities struct {
	// Compute reports whether the GPU supports compute shaders.
	Compute bool
	// CompressedFormats is the number of compressed texture formats the GPU supports.
	CompressedFormats int
}

// Device describes the hardware a game runs on, as far as Classify needs it.
type Device struct {
	// OS is the operating system, such as OSAndroid; empty when unknown.
	OS OS
	// Idiom is the kind of device, such as IdiomPhone.
	Idiom Idiom
	// Model is the hardware model, such as "iPhone15,2" or "Google Pixel 8"; empty when unknown.
	Model string
	// OSVersion is the operating system's version; on Android its Major is the API level.
	OSVersion OSVersion
	// CPUs is how many logical CPUs the process can use; 0 when unknown.
	CPUs int
	// GPU is the capabilities of the game's GPU device, nil when unknown; Classify starts any device at Low whose GPU lacks compute or compressed texture formats.
	GPU *GPUCapabilities
}

// Classify returns the level a device starts at when no device rule places it.
//
// Android starts Low, since NSGo reports neither its memory nor its GPU and core counts do not tell a budget phone from a flagship; measured frame times step it up. iPhones start High from the iPhone 13 (model iPhone14,x) on, Medium from the iPhone 11 (iPhone12,x) and Low before; iPads High from model iPad13,x on, Medium from iPad11,x and Low before. Desktops start High with 8 or more CPUs, Medium with 4 to 7 and Low with fewer. TVs and watches start Low. A device whose known GPU has no compute or no compressed texture formats starts Low on any OS; otherwise on the web phones start Low and tablets and desktops Medium. Anything unknown starts Medium.
func Classify(d Device) Level {
	switch d.Idiom {
	case IdiomTV, IdiomWatch:
		return Low
	}
	if d.GPU != nil && (!d.GPU.Compute || d.GPU.CompressedFormats == 0) {
		return Low
	}
	switch d.OS {
	case OSAndroid:
		return Low
	case OSIOS:
		if n, ok := appleGeneration(d.Model, "iPhone"); ok {
			return byGeneration(n, 14, 12)
		}
		if n, ok := appleGeneration(d.Model, "iPad"); ok {
			return byGeneration(n, 13, 11)
		}
		return Medium
	case OSMacOS, OSWindows, OSLinux:
		switch {
		case d.CPUs >= 8:
			return High
		case d.CPUs >= 4:
			return Medium
		case d.CPUs > 0:
			return Low
		}
		return Medium
	case OSWeb:
		if d.Idiom == IdiomPhone {
			return Low
		}
		return Medium
	default:
		return Medium
	}
}

// appleGeneration returns the major number of an Apple model identifier that starts with family, such as 15 for "iPhone15,2".
func appleGeneration(model, family string) (int, bool) {
	rest, ok := strings.CutPrefix(model, family)
	if !ok {
		return 0, false
	}
	major, _, ok := strings.Cut(rest, ",")
	if !ok {
		return 0, false
	}
	n, err := strconv.Atoi(major)
	if err != nil || n <= 0 {
		return 0, false
	}
	return n, true
}

func byGeneration(n, high, medium int) Level {
	switch {
	case n >= high:
		return High
	case n >= medium:
		return Medium
	default:
		return Low
	}
}
