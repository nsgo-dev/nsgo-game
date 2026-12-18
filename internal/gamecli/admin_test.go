package gamecli

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/admin"
)

// runAdmin runs game admin with args and stdin and returns its exit code, standard output and standard error.
func runAdmin(t *testing.T, stdin string, args ...string) (int, string, string) {
	t.Helper()
	a, stdout, stderr := newTestApp(t)
	a.stdin = strings.NewReader(stdin)
	code := run(append([]string{"admin"}, args...), a)
	return code, stdout.String(), stderr.String()
}

func TestAdminOperatorAddPasswdTOTP(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "operators.yaml")
	totpFile := filepath.Join(dir, "operators.totp.yaml")

	if code, _, stderr := runAdmin(t, "correct horse battery\n", "-file", file, "operator", "add", "-role", "owner", "ada"); code != 0 {
		t.Fatalf("add = %d: %s", code, stderr)
	}
	if code, _, _ := runAdmin(t, "", "-file", file, "operator", "add", "-role", "viewer", "-no-password", "ci"); code != 0 {
		t.Fatalf("add -no-password = %d", code)
	}
	ops, secrets, err := admin.LoadOperators(file)
	if err != nil {
		t.Fatal(err)
	}
	ada, _ := ops.Operator("ada")
	if ok, err := admin.VerifyPassword("correct horse battery", ada.Password); !ok || err != nil || ada.Role != admin.RoleOwner || ada.TOTP != "" || secrets != nil {
		t.Fatalf("ada = %+v, secrets %v, %v", ada, secrets, err)
	}
	if ci, ok := ops.Operator("ci"); !ok || ci.Password != "" || ci.TokensNotBefore == "" {
		t.Errorf("ci = %+v", ci)
	}
	data, _ := os.ReadFile(file)
	if strings.Contains(string(data), "correct horse") {
		t.Fatal("the operators file holds the plaintext password")
	}

	code, out, stderr := runAdmin(t, "", "-file", file, "operator", "totp", "ada")
	if code != 0 {
		t.Fatalf("totp = %d: %s", code, stderr)
	}
	m := regexp.MustCompile(`(?m)^secret: ([A-Z2-7]+)\nuri: (otpauth://totp/game-admin:ada\?\S+)$`).FindStringSubmatch(out)
	if m == nil || !strings.Contains(m[2], "secret="+m[1]) {
		t.Fatalf("totp output %q", out)
	}
	ops, secrets, err = admin.LoadOperators(file)
	if err != nil {
		t.Fatal(err)
	}
	if ada, _ := ops.Operator("ada"); ada.TOTP != admin.TOTPRequired {
		t.Errorf("ada.TOTP = %q", ada.TOTP)
	}
	key, ok := secrets.Secret("ada")
	if !ok || admin.TOTPCode(key, time.Now()) == "" {
		t.Fatal("no secret for ada")
	}
	if fi, err := os.Stat(totpFile); err != nil || (runtime.GOOS != "windows" && fi.Mode().Perm()&0o077 != 0) {
		t.Errorf("secrets file mode: %v, %v", fi.Mode(), err)
	}

	if code, _, _ := runAdmin(t, "another long password\n", "-file", file, "operator", "passwd", "ada"); code != 0 {
		t.Fatalf("passwd = %d", code)
	}
	ops, _, _ = admin.LoadOperators(file)
	ada, _ = ops.Operator("ada")
	if ok, _ := admin.VerifyPassword("another long password", ada.Password); !ok || ada.TOTP != admin.TOTPRequired {
		t.Errorf("after passwd ada = %+v", ada)
	}

	// add sets tokensNotBefore, so the tokens of an earlier operator with the same ID stay refused, and revoke-tokens moves it on.
	before := time.Now().UTC().Truncate(time.Second)
	if code, out, stderr := runAdmin(t, "", "-file", file, "operator", "revoke-tokens", "ci"); code != 0 || !strings.Contains(out, "ci") {
		t.Fatalf("revoke-tokens = %d: %s %s", code, out, stderr)
	}
	ops, _, _ = admin.LoadOperators(file)
	ci, _ := ops.Operator("ci")
	if nb, err := time.Parse(time.RFC3339, ci.TokensNotBefore); err != nil || nb.Before(before) {
		t.Errorf("ci.TokensNotBefore = %q after revoke-tokens, %v", ci.TokensNotBefore, err)
	}
	if code, _, stderr := runAdmin(t, "", "-file", file, "operator", "revoke-tokens", "nobody"); code != 1 || !strings.Contains(stderr, "no operator") {
		t.Errorf("revoke-tokens of an unknown operator = %d, %q", code, stderr)
	}

	if code, _, _ := runAdmin(t, "", "-file", file, "operator", "totp", "-off", "ada"); code != 0 {
		t.Fatalf("totp -off = %d", code)
	}
	if _, err := os.Stat(totpFile); !os.IsNotExist(err) {
		t.Errorf("secrets file left behind: %v", err)
	}
	if ops, _, err = admin.LoadOperators(file); err != nil {
		t.Fatal(err)
	} else if ada, _ := ops.Operator("ada"); ada.TOTP != "" {
		t.Errorf("ada.TOTP = %q after -off", ada.TOTP)
	}
}

func TestAdminRefusals(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "operators.yaml")
	for _, c := range []struct {
		stdin string
		args  []string
		code  int
		want  string
	}{
		{"", []string{"operator"}, 2, "expected operator"},
		{"", []string{"operator", "remove", "ada"}, 2, "unknown verb"},
		{"long enough password\n", []string{"operator", "add", "ada"}, 2, "needs -role"},
		{"short\n", []string{"operator", "add", "-role", "owner", "ada"}, 1, "password needs"},
		{"long enough password\n", []string{"operator", "add", "-role", "root", "ada"}, 1, "unknown role"},
		{"long enough password\n", []string{"operator", "add", "-role", "owner", "Ada"}, 1, "invalid operator id"},
		{"", []string{"operator", "passwd", "ada"}, 1, "does not exist"},
	} {
		code, _, stderr := runAdmin(t, c.stdin, append([]string{"-file", file}, c.args...)...)
		if code != c.code || !strings.Contains(stderr, c.want) {
			t.Errorf("%v = %d, %q; want %d and %q", c.args, code, stderr, c.code, c.want)
		}
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Errorf("a refused command wrote %s", file)
	}
	if code, _, _ := runAdmin(t, "long enough password\n", "-file", file, "operator", "add", "-role", "owner", "ada"); code != 0 {
		t.Fatal("add")
	}
	if code, _, stderr := runAdmin(t, "long enough password\n", "-file", file, "operator", "add", "-role", "owner", "ada"); code != 1 || !strings.Contains(stderr, "already has") {
		t.Errorf("second add = %d, %q", code, stderr)
	}
	if code, _, stderr := runAdmin(t, "", "-file", file, "operator", "totp", "nobody"); code != 1 || !strings.Contains(stderr, "no operator") {
		t.Errorf("totp of an unknown operator = %d, %q", code, stderr)
	}
}
