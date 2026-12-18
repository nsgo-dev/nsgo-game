package l10n_test

import (
	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"testing"
	"testing/fstest"
)

func TestAssetCatalogReadUsesLocaleFallback(t *testing.T) {
	c := l10n.NewAssetCatalog("en")
	c.Register("voice/intro", "en", "voice/en.wav")
	c.Register("voice/intro", "ja", "voice/ja.wav")
	b, asset, err := c.Read(fstest.MapFS{"voice/en.wav": &fstest.MapFile{Data: []byte("hello")}, "voice/ja.wav": &fstest.MapFile{Data: []byte("こんにちは")}}, "voice/intro", "ja-JP")
	if err != nil || string(b) != "こんにちは" || asset.ResolvedLocale != "ja" {
		t.Fatalf("read=%q asset=%+v err=%v", b, asset, err)
	}
}

func TestAssetCatalogReadRejectsNilFilesystem(t *testing.T) {
	c := l10n.NewAssetCatalog("en")
	c.Register("ui/title", "en", "ui/en.txt")
	if _, _, err := c.Read(nil, "ui/title", "en"); err == nil {
		t.Fatal("Read accepted a nil filesystem")
	}
}

func TestAssetCatalogReadRejectsNilCatalog(t *testing.T) {
	var c *l10n.AssetCatalog
	if _, _, err := c.Read(fstest.MapFS{}, "ui/title", "en"); err == nil {
		t.Fatal("Read accepted a nil catalog")
	}
}
