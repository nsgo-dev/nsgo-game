package jsonschema_test

import (
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/jsonschema"
)

func TestPatternMarshalAndValidate(t *testing.T) {
	s := &jsonschema.Schema{
		Types:   []jsonschema.Type{jsonschema.TypeString},
		Pattern: "^#([0-9a-fA-F]{6}|[0-9a-fA-F]{8})$",
	}
	raw, err := s.Marshal()
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	if !strings.Contains(string(raw), `"pattern": "^#([0-9a-fA-F]{6}|[0-9a-fA-F]{8})$"`) {
		t.Fatalf("Marshal output missing pattern:\n%s", raw)
	}

	for _, good := range []string{"#ffcc00", "#FFCC00", "#11223344"} {
		if err := s.Validate(good); err != nil {
			t.Errorf("Validate(%q) = %v, want nil", good, err)
		}
	}
	for _, bad := range []string{"", "#fff", "ffcc00", "red", "#1234567", "#gggggg"} {
		if err := s.Validate(bad); err == nil {
			t.Errorf("Validate(%q) = nil, want error", bad)
		}
	}

	badSchema := &jsonschema.Schema{
		Types:   []jsonschema.Type{jsonschema.TypeString},
		Pattern: "[unclosed",
	}
	if err := badSchema.Validate("abc"); err == nil || !strings.Contains(err.Error(), "invalid schema pattern") {
		t.Fatalf("Validate with invalid regex = %v, want invalid schema pattern error", err)
	}
}
