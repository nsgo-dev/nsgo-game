package repocheck_test

import (
	"bytes"
	"os"
	"strings"
	"testing"
)

// TestOpenAPISpecsPublished verifies that each service's embedded OpenAPI 3.1 description is published byte-for-byte under docs/public/schemas/ and linked from both the English and Chinese service guides.
func TestOpenAPISpecsPublished(t *testing.T) {
	specs := []struct {
		source    string
		published string
		url       string
		docs      []string
	}{
		{
			source:    "pkg/online/cloudsave/openapi.yaml",
			published: "docs/public/schemas/cloudsave-openapi.v1.yaml",
			url:       "https://nsgo.games/schemas/cloudsave-openapi.v1.yaml",
			docs:      []string{"docs/public/en/cloudsave.md", "docs/public/zh/cloudsave.md"},
		},
		{
			source:    "pkg/online/leaderboard/selfhost/openapi.yaml",
			published: "docs/public/schemas/leaderboard-selfhost-openapi.v1.yaml",
			url:       "https://nsgo.games/schemas/leaderboard-selfhost-openapi.v1.yaml",
			docs:      []string{"docs/public/en/leaderboard-selfhost.md", "docs/public/zh/leaderboard-selfhost.md"},
		},
		{
			source:    "pkg/online/accounts/openapi.yaml",
			published: "docs/public/schemas/accounts-openapi.v1.yaml",
			url:       "https://nsgo.games/schemas/accounts-openapi.v1.yaml",
			docs:      []string{"docs/public/en/accounts.md", "docs/public/zh/accounts.md"},
		},
		{
			source:    "pkg/online/economy/openapi.yaml",
			published: "docs/public/schemas/economy-openapi.v1.yaml",
			url:       "https://nsgo.games/schemas/economy-openapi.v1.yaml",
			docs:      []string{"docs/public/en/economy.md", "docs/public/zh/economy.md"},
		},
	}

	for _, s := range specs {
		want, err := os.ReadFile(s.source)
		if err != nil {
			t.Fatalf("read %s: %v", s.source, err)
		}
		got, err := os.ReadFile(s.published)
		if err != nil {
			t.Fatalf("read %s: %v", s.published, err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%s differs from %s; copy %s to %s", s.published, s.source, s.source, s.published)
		}
		for _, docPath := range s.docs {
			doc, err := os.ReadFile(docPath)
			if err != nil {
				t.Fatalf("read %s: %v", docPath, err)
			}
			text := string(doc)
			if !strings.Contains(text, s.url) {
				t.Errorf("%s does not link %s", docPath, s.url)
			}
			if !strings.Contains(text, "/v1/openapi.yaml") {
				t.Errorf("%s does not document GET /v1/openapi.yaml", docPath)
			}
		}
	}
}
