package remotefile_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/assets/remotefile"
)

// A Loader downloads the files a manifest lists, checks each one's size and SHA-256 digest and keeps it in its cache, so the second Fetch sends no request. Without Fetch in its Options it downloads over HTTP.
func ExampleLoader_Fetch() {
	const level = "level one"
	sum := sha256.Sum256([]byte(level))
	digest := hex.EncodeToString(sum[:])
	files := remotefile.NewLoader(context.Background(), remotefile.Options{
		Manifest: &remotefile.Manifest{
			Version: remotefile.ManifestVersion,
			Base:    "https://cdn.example.com/game/",
			Files:   []remotefile.Entry{{URI: "asset:one.level", Path: remotefile.HashedPath("one.level", digest), Size: int64(len(level)), SHA256: digest}},
		},
		Cache: remotefile.NewMemoryCache(),
		Fetch: func(_ context.Context, url string) (io.ReadCloser, int64, error) {
			fmt.Println("GET", url)
			return io.NopCloser(strings.NewReader(level)), int64(len(level)), nil
		},
	})
	for range 2 {
		data, err := files.Fetch(context.Background(), "asset:one.level", nil)
		fmt.Println(string(data), err)
	}
	// Output:
	// GET https://cdn.example.com/game/one.aa0ba8f8.level
	// level one <nil>
	// level one <nil>
}
