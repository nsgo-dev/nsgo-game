package library_test

import (
	"bytes"
	"errors"
	"os"
	"testing"

	"github.com/nsgo-dev/game/pkg/loaderr"
	"github.com/nsgo-dev/game/pkg/tooling/library"
	"go.yaml.in/yaml/v3"
)

// TestParseIndexSharedChecks runs the cases of testdata/index-checks.yaml, which apps/website/plugins/library.spec.ts runs through the website's loader too, so the two readers of library/index.yaml accept and refuse the same indexes.
func TestParseIndexSharedChecks(t *testing.T) {
	data, err := os.ReadFile("testdata/index-checks.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Cases []struct {
			Name  string `yaml:"name"`
			Field string `yaml:"field"`
			Index string `yaml:"index"`
		} `yaml:"cases"`
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&file); err != nil {
		t.Fatal(err)
	}
	if len(file.Cases) == 0 {
		t.Fatal("testdata/index-checks.yaml holds no cases")
	}
	for _, c := range file.Cases {
		t.Run(c.Name, func(t *testing.T) {
			_, err := library.ParseIndex([]byte(c.Index))
			if c.Field == "" {
				if err != nil {
					t.Fatalf("ParseIndex refused an index the case accepts: %v", err)
				}
				return
			}
			var le *loaderr.Error
			if !errors.As(err, &le) || le.Field != c.Field {
				t.Fatalf("ParseIndex = %v; want a load error at %s", err, c.Field)
			}
		})
	}
}
