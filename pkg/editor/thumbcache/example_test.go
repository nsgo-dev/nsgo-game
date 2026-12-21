package thumbcache_test

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/nsgo-dev/nsgo-game/pkg/editor/thumbcache"
)

func ExampleService() {
	dir, err := os.MkdirTemp("", "thumbcache-example-*")
	if err != nil {
		panic(err)
	}
	defer func() { _ = os.RemoveAll(dir) }()

	matPath := filepath.Join(dir, "materials", "gold.material.yaml")
	if err := os.MkdirAll(filepath.Dir(matPath), 0o755); err != nil {
		panic(err)
	}
	const matYAML = "type: material\nversion: 1\nname: Gold\nbaseColor: \"#d4af37\"\nmetallic: 0.9\nroughness: 0.25\n"
	if err := os.WriteFile(matPath, []byte(matYAML), 0o644); err != nil {
		panic(err)
	}

	svc := thumbcache.New(thumbcache.Config{
		ProjectRoot: dir,
		CacheDir:    filepath.Join(dir, ".nsgo", "cache", "thumbs"),
		Size:        64,
		Workers:     1,
	})
	defer func() { _ = svc.Close() }()

	req := thumbcache.Request{Path: "materials/gold.material.yaml", Kind: thumbcache.KindMaterial}
	_, _ = svc.Lookup(req)
	svc.Wait()
	res, ok := svc.Lookup(req)
	fmt.Println(ok, res.Err == nil, res.Image.Bounds().Dx(), res.Image.Bounds().Dy())
	// Output: true true 64 64
}
