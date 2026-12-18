package liveops

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"math"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"go.yaml.in/yaml/v3"
)

// AdsVersion is the schema version of an ads.yaml file.
const AdsVersion = 1

// AdsSchemaURL is the JSON Schema URL emitted by EncodeAds.
const AdsSchemaURL = "https://nsgo.games/schemas/ads.v1.json"

const adsSchemaComment = "# yaml-language-server: $schema=" + AdsSchemaURL

const (
	fixAds          = "write ads.yaml as version: 1 with an optional interstitialInterval and interstitialCap and a list of placements"
	fixAdsVersion   = "set version: 1"
	fixAdsPlacement = "give each placement a unique name, a kind of rewarded, interstitial or banner, and either unitId or per-platform units"
	fixAdsUnits     = "use lowercase platform names such as wechat or douyin with non-empty unit IDs"
	fixAdsBanner    = "set banner only on banner placements with non-negative left and top and a positive width in points"
)

// AdBannerFrame places a banner ad on screen in points: its left edge, top and width, which the platform scales its height to (matching miniprogram.BannerFrame).
type AdBannerFrame struct {
	// Left is the banner's left edge in points.
	Left float64 `yaml:"left,omitempty" schema:"minimum=0"`
	// Top is the banner's top edge in points.
	Top float64 `yaml:"top,omitempty" schema:"minimum=0"`
	// Width is the banner's width in points; the platform scales its height to fit.
	Width float64 `yaml:"width" schema:"required,exclusiveMinimum=0"`
}

// Validate checks that the banner frame's coordinates are finite, left and top are non-negative, and width is positive.
func (f AdBannerFrame) Validate() error {
	return f.validateAt("")
}

func (f AdBannerFrame) validateAt(prefix string) error {
	field := func(name string) string {
		if prefix == "" {
			return name
		}
		return prefix + "." + name
	}
	if math.IsNaN(f.Left) || math.IsInf(f.Left, 0) || f.Left < 0 || f.Left > math.MaxFloat32 {
		return loaderr.Errorf(field("left"), fixAdsBanner, "liveops: banner left must be a finite non-negative number")
	}
	if math.IsNaN(f.Top) || math.IsInf(f.Top, 0) || f.Top < 0 || f.Top > math.MaxFloat32 {
		return loaderr.Errorf(field("top"), fixAdsBanner, "liveops: banner top must be a finite non-negative number")
	}
	if math.IsNaN(f.Width) || math.IsInf(f.Width, 0) || f.Width <= 0 || f.Width > math.MaxFloat32 || float32(f.Width) <= 0 {
		return loaderr.Errorf(field("width"), fixAdsBanner, "liveops: banner width must be a finite positive number")
	}
	return nil
}

// AdPlacement declares a host placement and its platform unit ID or per-platform unit IDs.
type AdPlacement struct {
	// Name is the placement name the game passes to ShowRewarded, ShowInterstitial or ShowBanner; each name appears once in a file.
	Name string `yaml:"name" schema:"required,minLength=1"`
	// Kind is the ad kind the placement shows: rewarded, interstitial or banner.
	Kind AdKind `yaml:"kind" schema:"required,enum=rewarded|interstitial|banner"`
	// UnitID is the platform's ad unit ID when one file targets one platform; mutually exclusive with Units.
	UnitID string `yaml:"unitId,omitempty" schema:"minLength=1"`
	// Units maps each lowercase platform name (such as wechat or douyin, matching miniprogram.Platform) to its ad unit ID when one file serves several platforms; mutually exclusive with UnitID.
	Units map[string]string `yaml:"units,omitempty"`
	// Banner places a banner placement on screen in points; only allowed when Kind is banner.
	Banner *AdBannerFrame `yaml:"banner,omitempty"`
}

// UnitFor returns the placement's ad unit ID for platform: Units[platform] when Units is set (and false when platform has no entry), or UnitID when UnitID is set.
func (p AdPlacement) UnitFor(platform string) (string, bool) {
	if len(p.Units) > 0 {
		id, ok := p.Units[platform]
		return id, ok && id != ""
	}
	return p.UnitID, p.UnitID != ""
}

func (p AdPlacement) clone() AdPlacement {
	out := p
	if len(p.Units) > 0 {
		out.Units = maps.Clone(p.Units)
	}
	if p.Banner != nil {
		b := *p.Banner
		out.Banner = &b
	}
	return out
}

// AdsConfig is the root of a versioned, platform-neutral ads.yaml file.
type AdsConfig struct {
	// Version is the schema version; it must equal AdsVersion (1).
	Version int `yaml:"version" schema:"required"`
	// InterstitialInterval is the minimum time between two interstitials, written as a Go duration such as "30s" or "2m0s"; 0 or omitted means no interval.
	InterstitialInterval time.Duration `yaml:"interstitialInterval,omitempty"`
	// InterstitialCap is the most interstitials shown in one session; 0 or omitted means no cap.
	InterstitialCap int `yaml:"interstitialCap,omitempty" schema:"minimum=0"`
	// Placements lists the game's ad placements in declaration order.
	Placements []AdPlacement `yaml:"placements,omitempty"`
}

// adsConfigWire is AdsConfig as ParseAds decodes it, with the interval kept as text so an invalid duration is reported against its field.
type adsConfigWire struct {
	Version              int           `yaml:"version"`
	InterstitialInterval string        `yaml:"interstitialInterval,omitempty"`
	InterstitialCap      int           `yaml:"interstitialCap,omitempty"`
	Placements           []AdPlacement `yaml:"placements,omitempty"`
}

// ParseAds parses a strict versioned ads.yaml document. Unknown fields, trailing YAML documents, a missing or unsupported version, an invalid interval and invalid placements are refused with a *loaderr.Error that names the line and a fix.
func ParseAds(data []byte) (*AdsConfig, error) {
	cfg, err := parseAds(data)
	if err != nil {
		return nil, loaderr.Locate(err, "", data, fixAds)
	}
	return cfg, nil
}

// LoadAdsConfigFS reads name from fsys and parses it as a versioned ads.yaml file, attaching name to parse and validation errors.
func LoadAdsConfigFS(fsys fs.FS, name string) (*AdsConfig, error) {
	if fsys == nil {
		return nil, loaderr.Locate(errors.New("liveops: nil ads config filesystem"), name, nil, "pass a non-nil fs.FS containing ads.yaml")
	}
	data, err := fs.ReadFile(fsys, name)
	if err != nil {
		return nil, fmt.Errorf("liveops: read ads config %s: %w", name, err)
	}
	cfg, err := parseAds(data)
	if err != nil {
		return nil, loaderr.Locate(err, name, data, fixAds)
	}
	return cfg, nil
}

func parseAds(data []byte) (*AdsConfig, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, loaderr.Errorf("", fixAds, "liveops: empty ads.yaml")
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var wire adsConfigWire
	if err := dec.Decode(&wire); err != nil {
		return nil, fmt.Errorf("liveops: parse ads.yaml: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return nil, loaderr.Errorf("", "keep one YAML document in ads.yaml; remove the trailing --- document", "liveops: ads.yaml has trailing YAML documents")
		}
		return nil, fmt.Errorf("liveops: parse ads.yaml: %w", err)
	}
	interval := time.Duration(0)
	if wire.InterstitialInterval != "" {
		var err error
		interval, err = time.ParseDuration(wire.InterstitialInterval)
		if err != nil || interval < 0 {
			return nil, loaderr.Errorf("interstitialInterval", `write a non-negative Go duration such as "30s" or "2m0s"`, "liveops: invalid interstitialInterval %q", wire.InterstitialInterval)
		}
	}
	cfg := &AdsConfig{Version: wire.Version, InterstitialInterval: interval, InterstitialCap: wire.InterstitialCap, Placements: wire.Placements}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

// EncodeAds writes canonical YAML with a stable field and placement order.
func EncodeAds(cfg *AdsConfig) ([]byte, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	wire := adsConfigWire{Version: cfg.Version, InterstitialCap: cfg.InterstitialCap, Placements: cfg.Placements}
	if cfg.InterstitialInterval > 0 {
		wire.InterstitialInterval = cfg.InterstitialInterval.String()
	}
	b, err := yaml.Marshal(wire)
	if err != nil {
		return nil, err
	}
	return append([]byte(adsSchemaComment+"\n"), b...), nil
}

// Validate checks the ads file's version, caps, durations and placement vocabulary.
func (c *AdsConfig) Validate() error {
	if c == nil {
		return loaderr.Errorf("", fixAds, "liveops: nil ads config")
	}
	if c.Version != AdsVersion {
		return loaderr.Errorf("version", fixAdsVersion, "liveops: ads version must be %d", AdsVersion)
	}
	if c.InterstitialInterval < 0 {
		return loaderr.Errorf("interstitialInterval", "write a non-negative interval", "liveops: ad interval cannot be negative")
	}
	if c.InterstitialCap < 0 {
		return loaderr.Errorf("interstitialCap", "write a cap of 0 or more", "liveops: ad cap cannot be negative")
	}
	seen := make(map[string]struct{}, len(c.Placements))
	for i, p := range c.Placements {
		if p.Name == "" {
			return loaderr.Errorf(loaderr.Path("placements", i, "name"), fixAdsPlacement, "liveops: ad placement needs a name")
		}
		if p.Kind != Rewarded && p.Kind != Interstitial && p.Kind != Banner {
			return loaderr.Errorf(loaderr.Path("placements", i, "kind"), fixAdsPlacement, "liveops: unknown ad kind %q", p.Kind)
		}
		if p.UnitID == "" && len(p.Units) == 0 {
			return loaderr.Errorf(loaderr.Path("placements", i, "unitId"), fixAdsPlacement, "liveops: ad placement %q needs unitId or units", p.Name)
		}
		if p.UnitID != "" && len(p.Units) > 0 {
			return loaderr.Errorf(loaderr.Path("placements", i, "units"), fixAdsPlacement, "liveops: ad placement %q cannot set both unitId and units", p.Name)
		}
		if len(p.Units) > 0 {
			for _, plat := range slices.Sorted(maps.Keys(p.Units)) {
				if !isValidAdPlatform(plat) {
					return loaderr.Errorf(loaderr.Path("placements", i, "units"), fixAdsUnits, "liveops: invalid ad platform %q in placement %q", plat, p.Name)
				}
				if p.Units[plat] == "" {
					return loaderr.Errorf(loaderr.Path("placements", i, "units", plat), fixAdsUnits, "liveops: ad placement %q has an empty unitId for platform %q", p.Name, plat)
				}
			}
		}
		if p.Banner != nil {
			if p.Kind != Banner {
				return loaderr.Errorf(loaderr.Path("placements", i, "banner"), fixAdsBanner, "liveops: banner frame is only valid for banner placements")
			}
			if err := p.Banner.validateAt(loaderr.Path("placements", i, "banner")); err != nil {
				return err
			}
		}
		if _, ok := seen[p.Name]; ok {
			return loaderr.Errorf(loaderr.Path("placements", i, "name"), fixAdsPlacement, "liveops: duplicate ad placement %q", p.Name)
		}
		seen[p.Name] = struct{}{}
	}
	return nil
}

// isValidAdPlatform reports whether name is a lowercase platform identifier such as "wechat" or "douyin".
func isValidAdPlatform(name string) bool {
	if name == "" {
		return false
	}
	for i := range len(name) {
		c := name[i]
		isLower := c >= 'a' && c <= 'z'
		isDigit := c >= '0' && c <= '9'
		if i == 0 {
			if !isLower && !isDigit {
				return false
			}
			continue
		}
		if !isLower && !isDigit && c != '-' && c != '_' {
			return false
		}
	}
	return true
}
