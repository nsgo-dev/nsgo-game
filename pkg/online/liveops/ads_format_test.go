package liveops

import (
	"bytes"
	"errors"
	"io/fs"
	"math"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
)

func TestLoadAdsConfigFS(t *testing.T) {
	data := []byte("version: 1\nplacements:\n  - name: reward\n    kind: rewarded\n    unitId: reward-unit\n")
	cfg, err := LoadAdsConfigFS(fstest.MapFS{"ads.yaml": &fstest.MapFile{Data: data}}, "ads.yaml")
	if err != nil {
		t.Fatalf("LoadAdsConfigFS: %v", err)
	}
	if len(cfg.Placements) != 1 || cfg.Placements[0].UnitID != "reward-unit" {
		t.Fatalf("unexpected placements: %#v", cfg.Placements)
	}
}

func TestLoadAdsConfigFSMissingFile(t *testing.T) {
	_, err := LoadAdsConfigFS(fstest.MapFS{}, "ads.yaml")
	if err == nil {
		t.Fatal("LoadAdsConfigFS accepted a missing file")
	}
	if !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("err = %v, want fs.ErrNotExist", err)
	}
}

func TestLoadAdsConfigFSNilFS(t *testing.T) {
	if _, err := LoadAdsConfigFS(nil, "ads.yaml"); err == nil {
		t.Fatal("LoadAdsConfigFS accepted a nil fs.FS")
	}
}

func TestLoadAdsConfigFSErrorIncludesFilenameAndLine(t *testing.T) {
	data := []byte("version: 1\nunknown: true\n")
	_, err := LoadAdsConfigFS(fstest.MapFS{"config/ads.yaml": &fstest.MapFile{Data: data}}, "config/ads.yaml")
	if err == nil {
		t.Fatal("LoadAdsConfigFS accepted an unknown field")
	}
	le, ok := loaderr.As(err)
	if !ok {
		t.Fatalf("err = %T (%v), want *loaderr.Error", err, err)
	}
	if le.File != "config/ads.yaml" || le.Line != 2 {
		t.Fatalf("loaderr = %+v, want File=config/ads.yaml Line=2", le)
	}
}

func TestAdsConfigPerPlatformUnitsAndBannerFrameRoundTrip(t *testing.T) {
	raw := []byte(`version: 1
interstitialInterval: 45s
interstitialCap: 4
placements:
  - name: revive
    kind: rewarded
    units:
      wechat: wx-rv
      douyin: tt-rv
  - name: menu
    kind: banner
    units:
      wechat: wx-banner
      douyin: tt-banner
    banner:
      left: 16
      top: 560
      width: 300
`)
	cfg, err := ParseAds(raw)
	if err != nil {
		t.Fatalf("ParseAds: %v", err)
	}
	if u, ok := cfg.Placements[0].UnitFor("wechat"); !ok || u != "wx-rv" {
		t.Fatalf("UnitFor(wechat) = %q, %v; want wx-rv, true", u, ok)
	}
	if u, ok := cfg.Placements[0].UnitFor("douyin"); !ok || u != "tt-rv" {
		t.Fatalf("UnitFor(douyin) = %q, %v; want tt-rv, true", u, ok)
	}
	if u, ok := cfg.Placements[0].UnitFor("qq"); ok || u != "" {
		t.Fatalf("UnitFor(qq) = %q, %v; want empty, false", u, ok)
	}
	if cfg.Placements[1].Banner == nil || *cfg.Placements[1].Banner != (AdBannerFrame{Left: 16, Top: 560, Width: 300}) {
		t.Fatalf("banner = %+v", cfg.Placements[1].Banner)
	}

	enc1, err := EncodeAds(cfg)
	if err != nil {
		t.Fatalf("EncodeAds: %v", err)
	}
	again, err := ParseAds(enc1)
	if err != nil {
		t.Fatalf("ParseAds(EncodeAds): %v", err)
	}
	enc2, err := EncodeAds(again)
	if err != nil {
		t.Fatalf("EncodeAds(again): %v", err)
	}
	if !bytes.Equal(enc1, enc2) {
		t.Fatalf("non-deterministic round trip:\n%s\nvs\n%s", enc1, enc2)
	}
}

func TestAdsConfigValidationRejectsBadUnitsAndBanners(t *testing.T) {
	cases := []struct {
		name string
		yaml string
	}{
		{"neither unitId nor units", "version: 1\nplacements:\n  - name: revive\n    kind: rewarded\n"},
		{"both unitId and units", "version: 1\nplacements:\n  - name: revive\n    kind: rewarded\n    unitId: u1\n    units:\n      wechat: wx-1\n"},
		{"empty units map", "version: 1\nplacements:\n  - name: revive\n    kind: rewarded\n    units: {}\n"},
		{"empty unit value", "version: 1\nplacements:\n  - name: revive\n    kind: rewarded\n    units:\n      wechat: \"\"\n"},
		{"uppercase platform key", "version: 1\nplacements:\n  - name: revive\n    kind: rewarded\n    units:\n      WeChat: wx-1\n"},
		{"platform key with space", "version: 1\nplacements:\n  - name: revive\n    kind: rewarded\n    units:\n      \"we chat\": wx-1\n"},
		{"platform key leading hyphen", "version: 1\nplacements:\n  - name: revive\n    kind: rewarded\n    units:\n      \"-wechat\": wx-1\n"},
		{"banner on rewarded", "version: 1\nplacements:\n  - name: revive\n    kind: rewarded\n    unitId: u1\n    banner:\n      width: 300\n"},
		{"banner on interstitial", "version: 1\nplacements:\n  - name: level-end\n    kind: interstitial\n    unitId: u1\n    banner:\n      width: 300\n"},
		{"banner zero width", "version: 1\nplacements:\n  - name: menu\n    kind: banner\n    unitId: u1\n    banner:\n      left: 0\n      top: 0\n      width: 0\n"},
		{"banner negative width", "version: 1\nplacements:\n  - name: menu\n    kind: banner\n    unitId: u1\n    banner:\n      width: -10\n"},
		{"banner negative left", "version: 1\nplacements:\n  - name: menu\n    kind: banner\n    unitId: u1\n    banner:\n      left: -1\n      width: 300\n"},
		{"banner negative top", "version: 1\nplacements:\n  - name: menu\n    kind: banner\n    unitId: u1\n    banner:\n      top: -1\n      width: 300\n"},
		{"banner nan width", "version: 1\nplacements:\n  - name: menu\n    kind: banner\n    unitId: u1\n    banner:\n      width: .nan\n"},
		{"banner inf left", "version: 1\nplacements:\n  - name: menu\n    kind: banner\n    unitId: u1\n    banner:\n      left: .inf\n      width: 300\n"},
		{"banner unknown field", "version: 1\nplacements:\n  - name: menu\n    kind: banner\n    unitId: u1\n    banner:\n      width: 300\n      height: 100\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ParseAds([]byte(tc.yaml)); err == nil {
				t.Fatalf("ParseAds accepted invalid YAML:\n%s", tc.yaml)
			}
		})
	}

	for _, f := range []AdBannerFrame{
		{Left: math.NaN(), Width: 300},
		{Top: math.Inf(1), Width: 300},
		{Left: math.Inf(-1), Width: 300},
		{Width: math.NaN()},
		{Width: math.Inf(1)},
		{Width: math.MaxFloat64},
		{Left: math.MaxFloat64, Width: 300},
		{Top: math.MaxFloat64, Width: 300},
		{Width: 1e-300},
	} {
		if err := f.Validate(); err == nil {
			t.Fatalf("AdBannerFrame(%+v).Validate() = nil, want error", f)
		}
	}
}
