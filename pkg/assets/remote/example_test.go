package remote_test

import (
	"archive/zip"
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/assets/remote"
)

// ParsePackManifest reads the list of downloadable packs, and Compatible checks each against the running build.
func ExampleParsePackManifest() {
	packs, err := remote.ParsePackManifest([]byte(`{"packs": [
		{"id": "chapter-2", "url": "https://example.com/c2.zip", "version": "1.0.0", "min_build": 10, "sha256": "00"},
		{"id": "chapter-3", "url": "https://example.com/c3.zip", "version": "1.0.0", "min_build": 20, "sha256": "00"}
	]}`))
	if err != nil {
		fmt.Println(err)
		return
	}
	for _, p := range packs {
		fmt.Println(p.ID, p.Compatible(15))
	}
	// Output:
	// chapter-2 true
	// chapter-3 false
}

// SignPack produces the digest and signature a PackSpec carries, so a DLCManager given the public key refuses a pack that was altered.
func ExampleSignPack() {
	pub, priv, _ := ed25519.GenerateKey(strings.NewReader(strings.Repeat("seed", 16)))
	data := []byte("pack contents")
	digest, sig := remote.SignPack(priv, data)
	fmt.Println(digest)
	again, err := remote.SignPackDigest(priv, digest)
	fmt.Println(again == sig, err, len(pub))
	// Output:
	// 61eb17abac363f8e0bc21b11c814d31e7fcda74f2f505770e5ce2de2b69f8ffc
	// true <nil> 32
}

// A MemoryPackCache keeps downloaded packs in memory: a download goes to a part entry first and becomes the pack once committed.
func ExampleMemoryPackCache() {
	c := remote.NewMemoryPackCache()
	w, _ := c.OpenPartWriter("chapter-2@1.0.0", false)
	fmt.Fprint(w, "zip bytes")
	w.Close()
	fmt.Println(c.HasPart("chapter-2@1.0.0"), c.Has("chapter-2@1.0.0"))
	if err := c.CommitPart("chapter-2@1.0.0"); err != nil {
		fmt.Println(err)
		return
	}
	_, size, _ := c.Open("chapter-2@1.0.0")
	fmt.Println(c.HasPart("chapter-2@1.0.0"), c.Has("chapter-2@1.0.0"), size)
	// Output:
	// true false
	// false true 9
}

// SignManifest and AcceptManifest sign a remote.yaml manifest with Ed25519 and reject rolled-back serials.
func ExampleSignManifest() {
	pub, priv, _ := ed25519.GenerateKey(strings.NewReader(strings.Repeat("manifest", 8)))
	sum := sha256.Sum256([]byte("theme"))
	m := &remote.Manifest{
		Version: remote.ManifestVersion,
		Serial:  2,
		Base:    "https://cdn.example.com/game/",
		Files: []remote.Entry{{
			URI:    "asset:music/theme.m4a",
			Path:   remote.HashedPath("music/theme.m4a", hex.EncodeToString(sum[:])),
			Size:   5,
			SHA256: hex.EncodeToString(sum[:]),
		}},
	}
	_, _ = remote.SignManifest(priv, m)
	store := remote.NewMemoryManifestStore()
	fmt.Println(remote.AcceptManifest(m, pub, 0, store))
	// Output:
	// <nil>
}

// BuildPackDelta produces an entry-level delta archive that ApplyPackDelta turns back into the exact target pack ZIP.
func ExampleBuildPackDelta() {
	makeZip := func(files map[string]string) []byte {
		var b bytes.Buffer
		zw := zip.NewWriter(&b)
		for _, name := range []string{"a.txt", "b.txt"} {
			if body, ok := files[name]; ok {
				w, _ := zw.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate, Modified: time.Unix(0, 0).UTC()})
				_, _ = w.Write([]byte(body))
			}
		}
		_ = zw.Close()
		return b.Bytes()
	}
	v1 := makeZip(map[string]string{"a.txt": "same", "b.txt": "old"})
	v2 := makeZip(map[string]string{"a.txt": "same", "b.txt": "new"})
	var delta, rebuilt bytes.Buffer
	stats, _ := remote.BuildPackDelta(bytes.NewReader(v1), int64(len(v1)), bytes.NewReader(v2), int64(len(v2)), &delta)
	err := remote.ApplyPackDelta(bytes.NewReader(v1), int64(len(v1)), bytes.NewReader(delta.Bytes()), int64(delta.Len()), &rebuilt, remote.DefaultPackLimits())
	fmt.Println(stats.CopiedFiles, stats.PutFiles, err, bytes.Equal(rebuilt.Bytes(), v2))
	// Output:
	// 1 1 <nil> true
}
