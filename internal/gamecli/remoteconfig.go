package gamecli

import (
	"crypto/ed25519"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/authtoken"
	"github.com/nsgo-dev/nsgo-game/pkg/online/liveops/remoteconfig"
	"github.com/nsgo-dev/nsgo-game/pkg/online/liveops/schedule"
)

var remoteconfigVerbs = []string{"check", "sign", "diff", "keygen"}

// remoteconfigCommand validates, signs, diffs and generates Ed25519 signing keys for remoteconfig.yaml files.
var remoteconfigCommand = &command{
	name:    "remoteconfig",
	args:    "check|sign|diff|keygen [flags] [file...]",
	summary: "Validate, sign, diff and generate Ed25519 keys for remoteconfig.yaml files",
	define:  defineRemoteConfig,
	complete: map[string]completion{
		"": oneOf(remoteconfigVerbs...),
	},
}

func defineRemoteConfig(a *app, fs *flag.FlagSet) func() error {
	return func() error {
		args := fs.Args()
		if len(args) < 1 {
			return usagef("expected subcommand %s", strings.Join(remoteconfigVerbs, "|"))
		}
		verb := args[0]
		if !slices.Contains(remoteconfigVerbs, verb) {
			return usagef("unknown subcommand %q; use %s", verb, strings.Join(remoteconfigVerbs, ", "))
		}
		switch verb {
		case "check":
			return runRemoteConfigCheck(a, args[1:])
		case "sign":
			return runRemoteConfigSign(a, args[1:])
		case "diff":
			return runRemoteConfigDiff(a, args[1:])
		default:
			return runRemoteConfigKeygen(a, args[1:])
		}
	}
}

func runRemoteConfigCheck(a *app, args []string) error {
	vf := flag.NewFlagSet("game remoteconfig check", flag.ContinueOnError)
	vf.SetOutput(a.stderr)
	keyArg := vf.String("key", "", "Ed25519 public key (base64, PEM file, private key PEM file, or authtoken KeySet YAML) to verify the document signature")
	verifyFlag := vf.Bool("verify", false, "require and verify the document's Ed25519 signature (requires -key)")
	schedulePath := vf.String("schedule", "", "optional schedule.yaml `file` to cross-check experiment event windows against")
	if err := vf.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return err
		}
		return errUsageReported
	}
	if vf.NArg() != 1 {
		return usagef("game remoteconfig check takes one remoteconfig.yaml file")
	}
	path := vf.Arg(0)
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	doc, err := remoteconfig.Parse(data)
	if err != nil {
		return err
	}

	if *schedulePath != "" {
		sdata, err := os.ReadFile(*schedulePath)
		if err != nil {
			return err
		}
		sched, err := schedule.Load(sdata)
		if err != nil {
			return err
		}
		knownEvents := make(map[string]struct{}, len(sched.Events))
		for _, ev := range sched.Events {
			knownEvents[ev.ID] = struct{}{}
		}
		for _, exp := range doc.Experiments {
			if exp.Event != "" {
				if _, ok := knownEvents[exp.Event]; !ok {
					return fmt.Errorf("experiment %q references unknown schedule event %q (not found in %s)", exp.ID, exp.Event, *schedulePath)
				}
			}
		}
	}

	verified := false
	if *verifyFlag || *keyArg != "" {
		if *keyArg == "" {
			return usagef("game remoteconfig check -verify requires -key")
		}
		keys, err := loadRemoteConfigVerifyKeys(*keyArg)
		if err != nil {
			return err
		}
		if err := remoteconfig.Verify(doc, keys...); err != nil {
			return err
		}
		verified = true
	}

	sigStatus := "unsigned"
	if doc.Signature != "" {
		if verified {
			sigStatus = "verified"
		} else {
			sigStatus = "signed (unverified)"
		}
	}
	fmt.Fprintf(a.stdout, "ok: %s (serial=%d, keys=%d, rules=%d, experiments=%d, signature=%s)\n",
		path, doc.Serial, len(doc.Keys), len(doc.Rules), len(doc.Experiments), sigStatus)
	return nil
}

func runRemoteConfigSign(a *app, args []string) error {
	vf := flag.NewFlagSet("game remoteconfig sign", flag.ContinueOnError)
	vf.SetOutput(a.stderr)
	keyPath := vf.String("key", "", "Ed25519 PKCS #8 PEM private key `file` (required)")
	outPath := vf.String("out", "", "output `file` for the signed canonical YAML (defaults to stdout)")
	inPlace := vf.Bool("in-place", false, "overwrite the input file atomically with the signed canonical YAML")
	serial := vf.Int64("serial", -1, "set document serial to `n` (>= 0) before signing")
	if err := vf.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return err
		}
		return errUsageReported
	}
	if *keyPath == "" {
		return usagef("game remoteconfig sign requires -key")
	}
	if *inPlace && *outPath != "" {
		return usagef("game remoteconfig sign: -in-place and -out cannot be combined")
	}
	if vf.NArg() != 1 {
		return usagef("game remoteconfig sign takes one remoteconfig.yaml file")
	}
	inPath := vf.Arg(0)

	privPEM, err := os.ReadFile(*keyPath)
	if err != nil {
		return err
	}
	priv, err := authtoken.ParsePrivateKey(privPEM)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(inPath)
	if err != nil {
		return err
	}
	doc, err := remoteconfig.Parse(data)
	if err != nil {
		return err
	}
	if *serial >= 0 {
		doc.Serial = *serial
	}
	if _, err := remoteconfig.Sign(doc, priv); err != nil {
		return err
	}
	signedBytes, err := remoteconfig.Marshal(doc)
	if err != nil {
		return err
	}

	target := *outPath
	if *inPlace {
		target = inPath
	}
	pub := priv.Public().(ed25519.PublicKey)
	if target == "" {
		if _, err := a.stdout.Write(signedBytes); err != nil {
			return err
		}
		fmt.Fprintf(a.stderr, "signed %s with key %s (serial=%d)\n", inPath, remoteconfig.KeyID(pub), doc.Serial)
		return nil
	}
	if err := writeFileAtomicCLI(target, signedBytes, 0o644); err != nil {
		return err
	}
	fmt.Fprintf(a.stdout, "wrote signed %s with key %s (serial=%d)\n", target, remoteconfig.KeyID(pub), doc.Serial)
	return nil
}

func runRemoteConfigDiff(a *app, args []string) error {
	vf := flag.NewFlagSet("game remoteconfig diff", flag.ContinueOnError)
	vf.SetOutput(a.stderr)
	if err := vf.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return err
		}
		return errUsageReported
	}
	if vf.NArg() != 2 {
		return usagef("game remoteconfig diff takes two files: <old.yaml> <new.yaml>")
	}
	oldData, err := os.ReadFile(vf.Arg(0))
	if err != nil {
		return err
	}
	newData, err := os.ReadFile(vf.Arg(1))
	if err != nil {
		return err
	}
	oldDoc, err := remoteconfig.Parse(oldData)
	if err != nil {
		return fmt.Errorf("%s: %w", vf.Arg(0), err)
	}
	newDoc, err := remoteconfig.Parse(newData)
	if err != nil {
		return fmt.Errorf("%s: %w", vf.Arg(1), err)
	}
	_, err = a.stdout.Write([]byte(remoteconfig.Diff(oldDoc, newDoc).Format()))
	return err
}

func runRemoteConfigKeygen(a *app, args []string) error {
	vf := flag.NewFlagSet("game remoteconfig keygen", flag.ContinueOnError)
	vf.SetOutput(a.stderr)
	outPath := vf.String("out", "", "output `file` for the Ed25519 PKCS #8 PEM private key (0600); writes PEM to stdout when empty")
	force := vf.Bool("force", false, "overwrite -out if it already exists")
	if err := vf.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return err
		}
		return errUsageReported
	}
	if vf.NArg() != 0 {
		return usagef("game remoteconfig keygen takes no positional arguments")
	}
	priv, err := authtoken.GenerateKey(nil)
	if err != nil {
		return err
	}
	pemBytes, err := authtoken.MarshalPrivateKey(priv)
	if err != nil {
		return err
	}
	pub := priv.Public().(ed25519.PublicKey)
	if *outPath == "" {
		if _, err := a.stdout.Write(pemBytes); err != nil {
			return err
		}
		fmt.Fprintf(a.stderr, "key_id: %s\npublic_key: %s\n", remoteconfig.KeyID(pub), remoteconfig.FormatPublicKey(pub))
		return nil
	}
	if !*force {
		if _, err := os.Stat(*outPath); err == nil {
			return fmt.Errorf("%s already exists (pass -force to overwrite)", *outPath)
		}
	}
	if err := writeFileAtomicCLI(*outPath, pemBytes, 0o600); err != nil {
		return err
	}
	fmt.Fprintf(a.stdout, "wrote %s\nkey_id: %s\npublic_key: %s\n", *outPath, remoteconfig.KeyID(pub), remoteconfig.FormatPublicKey(pub))
	return nil
}

func loadRemoteConfigVerifyKeys(spec string) ([]ed25519.PublicKey, error) {
	// First try direct inline base64/PEM public key string.
	if pub, err := remoteconfig.ParsePublicKey(spec); err == nil {
		return []ed25519.PublicKey{pub}, nil
	}
	if strings.Contains(spec, "PRIVATE KEY") {
		return nil, errors.New("load verification key: pass a public key or a file path, not an inline private key")
	}
	data, err := os.ReadFile(spec)
	if err != nil {
		return nil, fmt.Errorf("load verification key %q: %w", spec, err)
	}
	if pub, err := remoteconfig.ParsePublicKey(string(data)); err == nil {
		return []ed25519.PublicKey{pub}, nil
	}
	if priv, err := authtoken.ParsePrivateKey(data); err == nil {
		return []ed25519.PublicKey{priv.Public().(ed25519.PublicKey)}, nil
	}
	if ks, err := authtoken.ParseKeySet(data); err == nil {
		keys := make([]ed25519.PublicKey, 0, len(ks.Keys))
		for _, k := range ks.Keys {
			pub, err := remoteconfig.ParsePublicKey(k.Key)
			if err != nil {
				return nil, err
			}
			keys = append(keys, pub)
		}
		return keys, nil
	}
	return nil, fmt.Errorf("load verification key %q: not a base64 Ed25519 public key, PEM key, or authtoken KeySet", spec)
}

func writeFileAtomicCLI(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".remoteconfig-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}
