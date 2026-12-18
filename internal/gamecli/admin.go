package gamecli

import (
	"bufio"
	"crypto/rand"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/admin"
)

// adminVerbs are what follows game admin operator.
var adminVerbs = []string{"add", "passwd", "totp", "revoke-tokens"}

// adminCommand edits a service's operators file, operators.yaml, and its TOTP secrets file.
var adminCommand = &command{
	name:    "admin",
	args:    "operator add|passwd|totp|revoke-tokens [flags] <id>",
	summary: "Add an operator to an operators file, set its password, enroll it for TOTP sign-in, or revoke its bearer tokens",
	define:  defineAdmin,
	complete: map[string]completion{
		"file": filePaths,
		"":     oneOf("operator"),
	},
}

func defineAdmin(a *app, fs *flag.FlagSet) func() error {
	file := fs.String("file", "operators.yaml", "the operators `file` to edit; its TOTP secrets are in the file of the same name ending in .totp.yaml")
	return func() error {
		args := fs.Args()
		if len(args) < 2 || args[0] != "operator" {
			return usagef("expected operator %s", strings.Join(adminVerbs, "|"))
		}
		verb := args[1]
		if !slices.Contains(adminVerbs, verb) {
			return usagef("unknown verb %q; use %s", verb, strings.Join(adminVerbs, ", "))
		}
		vf := flag.NewFlagSet("game admin operator "+verb, flag.ContinueOnError)
		vf.SetOutput(a.stderr)
		var role, issuer *string
		var totp, noPassword, off *bool
		switch verb {
		case "add":
			role = vf.String("role", "", "the operator's `role`: "+strings.Join(admin.BuiltinRoles(), ", ")+" or one defined under roles")
			totp = vf.Bool("totp", false, "also require a TOTP code at sign-in, and print the secret to enroll an authenticator app with")
			noPassword = vf.Bool("no-password", false, "add an operator without a password, which uses bearer tokens only, as a CI job does")
			issuer = vf.String("issuer", "game-admin", "the `name` authenticator apps show the TOTP entry under")
		case "passwd", "revoke-tokens":
		case "totp":
			off = vf.Bool("off", false, "stop requiring TOTP and remove the operator's secret")
			issuer = vf.String("issuer", "game-admin", "the `name` authenticator apps show the TOTP entry under")
		}
		if err := vf.Parse(args[2:]); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return err
			}
			return errUsageReported
		}
		if vf.NArg() != 1 {
			return usagef("game admin operator %s takes one operator id after its flags", verb)
		}
		id := vf.Arg(0)

		ops, secrets, err := readOperatorFiles(*file, verb == "add")
		if err != nil {
			return err
		}
		idx := slices.IndexFunc(ops.Operators, func(op admin.Operator) bool { return op.ID == id })
		switch verb {
		case "add":
			if idx >= 0 {
				return fmt.Errorf("%s already has an operator %q; use game admin operator passwd or totp to change it", *file, id)
			}
			if *role == "" {
				return usagef("game admin operator add needs -role")
			}
			if *totp && *noPassword {
				return usagef("-totp needs a password; drop -no-password")
			}
			// Tokens minted for an earlier operator with this ID stay refused.
			op := admin.Operator{ID: id, Role: *role, TokensNotBefore: tokensNotBefore(time.Now())}
			if !*noPassword {
				if op.Password, err = readNewPassword(a); err != nil {
					return err
				}
			}
			ops.Operators = append(ops.Operators, op)
			idx = len(ops.Operators) - 1
			if *totp {
				return enrollTOTP(a, *file, ops, secrets, idx, *issuer)
			}
			return writeOperatorsFile(*file, ops)
		case "passwd":
			if idx < 0 {
				return fmt.Errorf("%s has no operator %q; add it with game admin operator add", *file, id)
			}
			if ops.Operators[idx].Password, err = readNewPassword(a); err != nil {
				return err
			}
			return writeOperatorsFile(*file, ops)
		case "revoke-tokens":
			if idx < 0 {
				return fmt.Errorf("%s has no operator %q; add it with game admin operator add", *file, id)
			}
			ops.Operators[idx].TokensNotBefore = tokensNotBefore(time.Now())
			if err := writeOperatorsFile(*file, ops); err != nil {
				return err
			}
			fmt.Fprintf(a.stdout, "bearer tokens of %s issued before %s are refused\n", id, ops.Operators[idx].TokensNotBefore)
			return nil
		default: // totp
			if idx < 0 {
				return fmt.Errorf("%s has no operator %q; add it with game admin operator add", *file, id)
			}
			if *off {
				ops.Operators[idx].TOTP = ""
				secrets.Remove(id)
				// The operators file goes first, so the service never finds a required code without a secret.
				if err := writeOperatorsFile(*file, ops); err != nil {
					return err
				}
				return writeTOTPFile(*file, secrets)
			}
			if ops.Operators[idx].Password == "" {
				return fmt.Errorf("operator %q has no password; set one with game admin operator passwd first", id)
			}
			return enrollTOTP(a, *file, ops, secrets, idx, *issuer)
		}
	}
}

// tokensNotBefore returns the TokensNotBefore that refuses every token issued up to now: now rounded up to a whole second, since a token's issue time is in whole seconds.
func tokensNotBefore(now time.Time) string {
	t := now.UTC().Truncate(time.Second)
	if t.Before(now) {
		t = t.Add(time.Second)
	}
	return t.Format(time.RFC3339)
}

// enrollTOTP gives operator idx a new TOTP secret, requires it at sign-in, writes both files and prints the secret and its otpauth:// URI.
func enrollTOTP(a *app, file string, ops *admin.Operators, secrets *admin.TOTPSecrets, idx int, issuer string) error {
	secret, err := admin.NewTOTPSecret(rand.Reader)
	if err != nil {
		return err
	}
	op := &ops.Operators[idx]
	op.TOTP = admin.TOTPRequired
	secrets.Set(op.ID, secret)
	// Validate both before writing either, so a bad role or ID leaves the files alone.
	if err := ops.Validate(); err != nil {
		return err
	}
	// The secret goes first, so the service never finds a required code without a secret.
	if err := writeTOTPFile(file, secrets); err != nil {
		return err
	}
	if err := writeOperatorsFile(file, ops); err != nil {
		return err
	}
	fmt.Fprintf(a.stdout, "secret: %s\nuri: %s\n", secret, admin.TOTPURI(issuer, op.ID, secret))
	return nil
}

// readOperatorFiles reads the operators file and its TOTP secrets file. With create, a missing operators file reads as an empty one; a missing secrets file always reads as an empty one.
func readOperatorFiles(file string, create bool) (*admin.Operators, *admin.TOTPSecrets, error) {
	ops := &admin.Operators{Version: admin.OperatorsVersion, Operators: []admin.Operator{}}
	data, err := os.ReadFile(file)
	switch {
	case err == nil:
		if ops, err = admin.ParseOperators(data); err != nil {
			return nil, nil, fmt.Errorf("%s: %w", file, err)
		}
	case errors.Is(err, fs.ErrNotExist) && create:
	case errors.Is(err, fs.ErrNotExist):
		return nil, nil, fmt.Errorf("%s does not exist; create it with game admin operator add", file)
	default:
		return nil, nil, err
	}
	secrets := &admin.TOTPSecrets{Version: admin.TOTPSecretsVersion, Secrets: []admin.TOTPSecret{}}
	totpPath := admin.TOTPPath(file)
	data, err = os.ReadFile(totpPath)
	switch {
	case err == nil:
		if secrets, err = admin.ParseTOTPSecrets(data); err != nil {
			return nil, nil, fmt.Errorf("%s: %w", totpPath, err)
		}
	case !errors.Is(err, fs.ErrNotExist):
		return nil, nil, err
	}
	return ops, secrets, nil
}

// writeOperatorsFile validates and writes the operators file, readable by all, since it holds no secret in the clear.
func writeOperatorsFile(file string, ops *admin.Operators) error {
	data, err := ops.Marshal()
	if err != nil {
		return err
	}
	return writeFileAtomic(file, data, 0o644)
}

// writeTOTPFile writes the TOTP secrets file readable by its owner alone, or removes it when it holds no secret.
func writeTOTPFile(file string, secrets *admin.TOTPSecrets) error {
	path := admin.TOTPPath(file)
	if len(secrets.Secrets) == 0 {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	data, err := secrets.Marshal()
	if err != nil {
		return err
	}
	return writeFileAtomic(path, data, 0o600)
}

// readNewPassword reads a password from the first line of stdin and returns its hash. The line is echoed when stdin is a terminal, so pipe it in from a password manager or a secret store.
func readNewPassword(a *app) (string, error) {
	fmt.Fprintf(a.stderr, "password (%d characters or more), on one line of stdin: ", admin.MinPasswordLength)
	line, err := bufio.NewReader(a.stdin).ReadString('\n')
	if err != nil && !(errors.Is(err, io.EOF) && line != "") {
		fmt.Fprintln(a.stderr)
		return "", fmt.Errorf("read the password from stdin: %w", err)
	}
	fmt.Fprintln(a.stderr)
	password := strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
	return admin.HashPassword(password, rand.Reader)
}

// writeFileAtomic replaces path with data through a temporary file in the same directory and a rename, so a service reloading the file never reads half of it.
func writeFileAtomic(path string, data []byte, perm fs.FileMode) (err error) {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+"-*")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, os.Remove(tmp.Name()))
		}
	}()
	_, werr := tmp.Write(data)
	if err := errors.Join(werr, tmp.Chmod(perm), tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
