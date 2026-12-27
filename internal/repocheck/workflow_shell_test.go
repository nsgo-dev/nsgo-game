package repocheck_test

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

var (
	subshellStart = regexp.MustCompile(`^(\s*)\($`)
	setErrexit    = regexp.MustCompile(`^\s*set -[a-z]*e`)
)

// maskedSubshells returns the lines of script on which a subshell that relies on set -e opens although its exit status is tested with ||. Bash ignores set -e throughout such a subshell, even where it is set inside, so only the last command's failure counts.
func maskedSubshells(script string) []int {
	lines := strings.Split(script, "\n")
	var found []int
	for i, line := range lines {
		m := subshellStart.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		end := slices.IndexFunc(lines[i:], func(l string) bool { return strings.HasPrefix(l, m[1]+")") })
		if end > 0 && strings.HasPrefix(lines[i+end], m[1]+") ||") && slices.ContainsFunc(lines[i:i+end], setErrexit.MatchString) {
			found = append(found, i+1)
		}
	}
	return found
}

// TestWorkflowSubshellsReportFailures keeps workflow steps from passing when a command inside a subshell fails: ci.yml's examples step ran `( set -e; test; check ) || failed=1` and reported only check's failure, so an example's failing tests passed.
func TestWorkflowSubshellsReportFailures(t *testing.T) {
	files, err := filepath.Glob(filepath.Join(".github", "workflows", "*.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("no workflow found")
	}
	for _, name := range files {
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range maskedSubshells(string(data)) {
			t.Errorf("%s:%d: || turns set -e off inside this subshell, so only its last command can fail it; join its commands with &&", name, line)
		}
	}
}

func TestMaskedSubshells(t *testing.T) {
	for _, tc := range []struct {
		name, script string
		want         []int
	}{
		{"errexit under ||", "for e in a; do\n  (\n    set -euo pipefail\n    test\n    check\n  ) || failed=1\ndone\n", []int{2}},
		{"joined with &&", "(\n  test &&\n    check\n) || failed=1\n", nil},
		{"status not tested", "(\n  set -e\n  test\n  check\n)\n", nil},
		{"failure ignored on purpose", "(\n  test\n  check\n) || true\n", nil},
	} {
		if got := maskedSubshells(tc.script); fmt.Sprint(got) != fmt.Sprint(tc.want) {
			t.Errorf("%s: lines %v, want %v", tc.name, got, tc.want)
		}
	}
}
