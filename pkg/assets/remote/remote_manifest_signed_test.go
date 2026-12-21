//go:build !js

package remote_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"path/filepath"
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/loaderrtest"
	"github.com/nsgo-dev/nsgo-game/pkg/assets"
	"github.com/nsgo-dev/nsgo-game/pkg/assets/remote"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestSignedRemoteManifestAndRollbackProtection(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	otherPub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	blobV1 := []byte("remote-asset-v1")
	sumV1 := sha256.Sum256(blobV1)
	shaV1 := hex.EncodeToString(sumV1[:])

	blobV2 := []byte("remote-asset-v2-updated")
	sumV2 := sha256.Sum256(blobV2)
	shaV2 := hex.EncodeToString(sumV2[:])

	m1 := &remote.Manifest{
		Version: remote.ManifestVersion,
		Serial:  1,
		Base:    "https://cdn.example.com/game/",
		Files: []remote.Entry{{
			URI:    "asset:data/cfg.json",
			Path:   remote.HashedPath("data/cfg.json", shaV1),
			Size:   int64(len(blobV1)),
			SHA256: shaV1,
		}},
	}
	sig1, err := remote.SignManifest(priv, m1)
	if err != nil {
		t.Fatalf("SignManifest: %v", err)
	}
	if sig1 == "" || m1.Signature != sig1 {
		t.Fatalf("unexpected signature: %q vs %q", sig1, m1.Signature)
	}

	// Encode -> Parse round-trip preserves signature and verifies cleanly.
	yaml1, err := remote.EncodeManifest(m1)
	if err != nil {
		t.Fatalf("EncodeManifest: %v", err)
	}
	parsed1, err := remote.ParseManifest(yaml1)
	if err != nil {
		t.Fatalf("ParseManifest: %v", err)
	}
	if err := remote.VerifyManifest(pub, parsed1); err != nil {
		t.Fatalf("VerifyManifest: %v", err)
	}
	if err := remote.VerifyManifest(otherPub, parsed1); !errors.Is(err, remote.ErrInvalidSignature) {
		t.Fatalf("VerifyManifest wrong key = %v, want ErrInvalidSignature", err)
	}

	// Tampering any covered field must invalidate the signature.
	cloneM1 := func() *remote.Manifest {
		cp := *parsed1
		cp.Files = append([]remote.Entry(nil), parsed1.Files...)
		return &cp
	}
	tamperCases := []struct {
		name   string
		mutate func(*remote.Manifest)
	}{
		{"serial", func(m *remote.Manifest) { m.Serial = 2 }},
		{"base", func(m *remote.Manifest) { m.Base = "https://evil.example.com/game/" }},
		{"uri", func(m *remote.Manifest) { m.Files[0].URI = "asset:data/other.json" }},
		{"path", func(m *remote.Manifest) { m.Files[0].Path = "data/other.json" }},
		{"size", func(m *remote.Manifest) { m.Files[0].Size = 999 }},
		{"sha256", func(m *remote.Manifest) { m.Files[0].SHA256 = shaV2 }},
		{"missing_signature", func(m *remote.Manifest) { m.Signature = "" }},
	}
	for _, tc := range tamperCases {
		t.Run("tamper_"+tc.name, func(t *testing.T) {
			m := cloneM1()
			tc.mutate(m)
			if err := remote.VerifyManifest(pub, m); !errors.Is(err, remote.ErrInvalidSignature) {
				t.Fatalf("VerifyManifest after tampering %s = %v, want ErrInvalidSignature", tc.name, err)
			}
		})
	}

	// Malformed signature in YAML reports located *loaderr.Error.
	badSigYAML := "version: 1\nserial: 1\nsignature: '%%%'\n"
	_, err = remote.ParseManifest([]byte(badSigYAML))
	loaderrtest.Expect(t, loaderr.WithFile(err, "remote.yaml"), "remote.yaml", 3)

	// Rollback protection with FileManifestStore and MemoryManifestStore.
	for _, tc := range []struct {
		name  string
		store func(t *testing.T) remote.ManifestStore
	}{
		{"memory", func(t *testing.T) remote.ManifestStore { return remote.NewMemoryManifestStore() }},
		{"file", func(t *testing.T) remote.ManifestStore {
			return remote.NewFileManifestStore(filepath.Join(t.TempDir(), "state", "remote.yaml"))
		}},
	} {
		t.Run("rollback_"+tc.name, func(t *testing.T) {
			store := tc.store(t)

			// Serial 0 is refused when a rollback store is configured.
			zeroSerial := &remote.Manifest{Version: remote.ManifestVersion, Base: "https://cdn.example.com/"}
			_, _ = remote.SignManifest(priv, zeroSerial)
			if err := remote.AcceptManifest(zeroSerial, pub, 0, store); !errors.Is(err, remote.ErrManifestRollback) {
				t.Fatalf("serial 0 with store = %v, want ErrManifestRollback", err)
			}

			// Accept serial 1.
			if err := remote.AcceptManifest(parsed1, pub, 0, store); err != nil {
				t.Fatalf("AcceptManifest serial 1: %v", err)
			}
			// Re-accepting the exact same manifest at serial 1 succeeds (normal restart).
			if err := remote.AcceptManifest(parsed1, pub, 0, store); err != nil {
				t.Fatalf("re-accept identical serial 1: %v", err)
			}

			// A different manifest validly signed with the SAME serial 1 is refused.
			equivocating := &remote.Manifest{
				Version: remote.ManifestVersion,
				Serial:  1,
				Base:    "https://cdn.example.com/game/",
				Files: []remote.Entry{{
					URI:    "asset:data/cfg.json",
					Path:   remote.HashedPath("data/cfg.json", shaV2),
					Size:   int64(len(blobV2)),
					SHA256: shaV2,
				}},
			}
			_, _ = remote.SignManifest(priv, equivocating)
			if err := remote.AcceptManifest(equivocating, pub, 0, store); !errors.Is(err, remote.ErrManifestRollback) {
				t.Fatalf("equivocating serial 1 = %v, want ErrManifestRollback", err)
			}

			// Advance to serial 2.
			m2 := &remote.Manifest{
				Version: remote.ManifestVersion,
				Serial:  2,
				Base:    "https://cdn.example.com/game/",
				Files: []remote.Entry{{
					URI:    "asset:data/cfg.json",
					Path:   remote.HashedPath("data/cfg.json", shaV2),
					Size:   int64(len(blobV2)),
					SHA256: shaV2,
				}},
			}
			_, _ = remote.SignManifest(priv, m2)
			if err := remote.AcceptManifest(m2, pub, 0, store); err != nil {
				t.Fatalf("AcceptManifest serial 2: %v", err)
			}

			// Rollback to serial 1 is refused.
			if err := remote.AcceptManifest(parsed1, pub, 0, store); !errors.Is(err, remote.ErrManifestRollback) {
				t.Fatalf("rollback to serial 1 = %v, want ErrManifestRollback", err)
			}
		})
	}

	// Integration with assets.Manager + remote.With: rejects tampered/rolled-back manifests.
	t.Run("manager_enforces_signature_and_rollback", func(t *testing.T) {
		store := remote.NewMemoryManifestStore()

		loadWith := func(opts remote.Options) ([]byte, error) {
			var mgr *assets.Manager
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				mgr = assets.NewManager(cx, remote.With(opts))
				mgr.Group("g").AddBytes("cfg", "asset:data/cfg.json")
				return core.View{}
			})
			done := make(chan error, 1)
			mgr.LoadGroup("g", func(err error) { done <- err })
			if err := waitGroupDone(t, app, done); err != nil {
				return nil, err
			}
			b, _ := mgr.Bytes("cfg")
			return b, nil
		}

		// Unsigned manifest fails when PublicKey is set.
		unsigned := cloneM1()
		unsigned.Signature = ""
		if _, err := loadWith(remote.Options{
			Manifest:  unsigned,
			PublicKey: pub,
		}); !errors.Is(err, remote.ErrInvalidSignature) {
			t.Fatalf("unsigned manifest load err = %v, want ErrInvalidSignature", err)
		}

		// Valid signed serial 2 succeeds and records serial 2 in store.
		m2 := &remote.Manifest{
			Version: remote.ManifestVersion,
			Serial:  2,
			Base:    "https://cdn.example.com/game/",
			Files: []remote.Entry{{
				URI:    "asset:data/cfg.json",
				Path:   remote.HashedPath("data/cfg.json", shaV2),
				Size:   int64(len(blobV2)),
				SHA256: shaV2,
			}},
		}
		_, _ = remote.SignManifest(priv, m2)
		got, err := loadWith(remote.Options{
			Manifest:      m2,
			PublicKey:     pub,
			ManifestStore: store,
			Fetch: func(_ context.Context, _ string) (io.ReadCloser, int64, error) {
				return io.NopCloser(bytes.NewReader(blobV2)), int64(len(blobV2)), nil
			},
		})
		if err != nil || !bytes.Equal(got, blobV2) {
			t.Fatalf("signed manifest load = %q, %v; want %q", got, err, blobV2)
		}

		// Next launch presented with older serial 1 is refused with ErrManifestRollback.
		if _, err := loadWith(remote.Options{
			Manifest:      parsed1,
			PublicKey:     pub,
			ManifestStore: store,
		}); !errors.Is(err, remote.ErrManifestRollback) {
			t.Fatalf("rolled-back manifest load err = %v, want ErrManifestRollback", err)
		}

		// MinSerial alone rejects manifests below floor.
		if _, err := loadWith(remote.Options{
			Manifest:  m2,
			PublicKey: pub,
			MinSerial: 5,
		}); !errors.Is(err, remote.ErrManifestRollback) {
			t.Fatalf("below MinSerial load err = %v, want ErrManifestRollback", err)
		}
	})
}
