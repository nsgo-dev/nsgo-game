package admin_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/loaderrtest"
	"github.com/nsgo-dev/nsgo-game/pkg/online/admin"
)

func TestParseOperatorsLoadErrors(t *testing.T) {
	t.Run("unknown field", func(t *testing.T) {
		data := []byte("version: 1\noperators:\n  - id: ada\n    role: owner\n    pasword: x\n")
		_, err := admin.ParseOperators(data)
		loaderrtest.Expect(t, err, "", 5)
	})
	t.Run("unknown role", func(t *testing.T) {
		data := []byte("version: 1\noperators:\n  - id: ada\n    role: root\n")
		_, err := admin.ParseOperators(data)
		loaderrtest.ExpectField(t, err, "", data, "operators[0].role")
	})
	t.Run("plaintext password", func(t *testing.T) {
		data := []byte("version: 1\noperators:\n  - id: ada\n    role: owner\n    password: hunter2hunter2\n")
		_, err := admin.ParseOperators(data)
		loaderrtest.ExpectField(t, err, "", data, "operators[0].password")
	})
	t.Run("newer version", func(t *testing.T) {
		data := []byte("version: 2\noperators: []\n")
		_, err := admin.ParseOperators(data)
		loaderrtest.ExpectField(t, err, "", data, "version")
	})
}

func TestParseTOTPSecretsLoadErrors(t *testing.T) {
	data := []byte("version: 1\nsecrets:\n  - operator: ada\n    secret: not-base32\n")
	_, err := admin.ParseTOTPSecrets(data)
	loaderrtest.ExpectField(t, err, "", data, "secrets[0].secret")
}

func TestLoadOperatorsNamesTheFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "operators.yaml")
	data := []byte("version: 1\noperators:\n  - id: ada\n    role: root\n")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	_, _, err := admin.LoadOperators(path)
	loaderrtest.ExpectField(t, err, path, data, "operators[0].role")
}
