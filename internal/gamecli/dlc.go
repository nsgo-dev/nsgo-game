package gamecli

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/dlc"
)

var dlcCommand = &command{
	name: "dlc", summary: "Build, diff, and verify signed downloadable-content packs", args: "build|diff|verify [flags] file", define: defineDLC,
}

func defineDLC(a *app, fs *flag.FlagSet) func() error {
	root := fs.String("root", "resources", "directory of built assets to include")
	out := fs.String("out", "dist/packs", "directory for the ZIP, delta, manifest, and catalog")
	url := fs.String("url", "", "base URL written into manifest and catalog entries")
	key := fs.String("key", "", "Ed25519 public key for verify, as hex or base64")
	serial := fs.Uint64("serial", 0, "catalog serial number (auto-increments when 0)")
	baseVersion := fs.String("base-version", "", "base pack version recorded in delta metadata (inferred from base filename when empty)")
	return func() error {
		if fs.NArg() < 2 {
			return usagef("expected build, diff, or verify and input file path(s)")
		}
		switch fs.Arg(0) {
		case "build":
			if fs.NArg() != 2 {
				return usagef("usage: game dlc build [flags] definition.yaml")
			}
			data, err := os.ReadFile(fs.Arg(1))
			if err != nil {
				return err
			}
			d, err := dlc.ParseDefinition(data)
			if err != nil {
				return err
			}
			var private ed25519.PrivateKey
			if encoded := os.Getenv("GAME_PACK_KEY"); encoded != "" {
				private, err = parseKey(encoded, ed25519.PrivateKeySize)
				if err != nil {
					return fmt.Errorf("GAME_PACK_KEY: %w", err)
				}
			}
			r, err := dlc.Build(d, dlc.BuildOptions{Root: *root, OutputDir: *out, BaseURL: *url, PrivateKey: private, Serial: *serial})
			if err != nil {
				return err
			}
			fmt.Fprintf(a.stdout, "%s\n%s\n%s\n", r.PackPath, r.ManifestPath, r.CatalogPath)
			return nil
		case "diff":
			if fs.NArg() != 3 {
				return usagef("usage: game dlc diff [flags] base.zip target.zip")
			}
			var private ed25519.PrivateKey
			if encoded := os.Getenv("GAME_PACK_KEY"); encoded != "" {
				var err error
				private, err = parseKey(encoded, ed25519.PrivateKeySize)
				if err != nil {
					return fmt.Errorf("GAME_PACK_KEY: %w", err)
				}
			}
			r, err := dlc.BuildDelta(fs.Arg(1), fs.Arg(2), dlc.DeltaOptions{
				OutputDir:   *out,
				BaseURL:     *url,
				BaseVersion: *baseVersion,
				PrivateKey:  private,
				Serial:      *serial,
			})
			if err != nil {
				return err
			}
			fmt.Fprintln(a.stdout, r.DeltaPath)
			if r.CatalogPath != "" {
				fmt.Fprintln(a.stdout, r.CatalogPath)
			}
			return nil
		case "verify":
			if fs.NArg() != 2 {
				return usagef("usage: game dlc verify [flags] catalog.json|manifest.json")
			}
			var public ed25519.PublicKey
			if *key != "" {
				b, err := parseKey(*key, ed25519.PublicKeySize)
				if err != nil {
					return fmt.Errorf("-key: %w", err)
				}
				public = b
			}
			return dlc.Verify(fs.Arg(1), public)
		default:
			return usagef("unknown dlc action %q (want build, diff, or verify)", fs.Arg(0))
		}
	}
}

func parseKey(encoded string, size int) ([]byte, error) {
	b, err := hex.DecodeString(strings.TrimSpace(encoded))
	if err != nil {
		b, err = base64.StdEncoding.DecodeString(strings.TrimSpace(encoded))
	}
	if err != nil {
		return nil, errors.New("expected hex or base64")
	}
	if len(b) != size {
		return nil, fmt.Errorf("expected %d bytes", size)
	}
	return b, nil
}
