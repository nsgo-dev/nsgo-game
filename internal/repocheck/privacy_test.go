package repocheck_test

import (
	"bytes"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/internal/repocheck"
)

// trackedFiles lists the files Git tracks in the repository at the working directory.
func trackedFiles(t *testing.T) []string {
	t.Helper()
	out, err := exec.Command("git", "ls-files", "-z").Output()
	if err != nil {
		t.Fatalf("git ls-files: %v", err)
	}
	return strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00")
}

func readPrivacyExemptions(t *testing.T) repocheck.Exemptions {
	t.Helper()
	data, err := os.ReadFile(repocheck.PrivacyExemptionsPath)
	if err != nil {
		t.Fatal(err)
	}
	x, err := repocheck.ParsePrivacyExemptions(data)
	if err != nil {
		t.Fatal(err)
	}
	return x
}

// TestNoPrivateFindings scans every tracked file for private files, personal home paths and secrets, minus the reviewed exemptions, and also fails on an exemption that no longer matches anything.
func TestNoPrivateFindings(t *testing.T) {
	findings, err := repocheck.ScanPrivacy(os.DirFS("."), trackedFiles(t))
	if err != nil {
		t.Fatal(err)
	}
	kept, unused := repocheck.ApplyPrivacyExemptions(findings, readPrivacyExemptions(t))
	for _, f := range kept {
		t.Errorf("%s: remove it (and rotate the credential if it is real), or add a reasoned entry to %s if it is synthetic", f, repocheck.PrivacyExemptionsPath)
	}
	for _, e := range unused {
		t.Errorf("%s: exemption for %s (pattern %q) matches nothing; remove it", repocheck.PrivacyExemptionsPath, e.Path, e.Pattern)
	}
}

func TestPrivacyExemptionsRoundTrip(t *testing.T) {
	data, err := os.ReadFile(repocheck.PrivacyExemptionsPath)
	if err != nil {
		t.Fatal(err)
	}
	x, err := repocheck.ParsePrivacyExemptions(data)
	if err != nil {
		t.Fatal(err)
	}
	got, err := repocheck.EncodePrivacyExemptions(x)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, data) {
		t.Fatalf("%s does not round-trip; re-encoded:\n%s", repocheck.PrivacyExemptionsPath, got)
	}
}

func TestPrivacyExemptionsRefuseInvalid(t *testing.T) {
	for name, doc := range map[string]string{
		"unknown field":  "version: 1\nentries:\n  - path: a.md\n    why: synthetic\n",
		"no reason":      "version: 1\nentries:\n  - path: a.md\n    pattern: x\n",
		"blank reason":   "version: 1\nentries:\n  - path: a.md\n    reason: \"  \"\n",
		"no path":        "version: 1\nentries:\n  - pattern: x\n    reason: synthetic\n",
		"unclean path":   "version: 1\nentries:\n  - path: ./a.md\n    reason: synthetic\n",
		"wrong version":  "version: 2\nentries: []\n",
		"unsorted":       "version: 1\nentries:\n  - path: b.md\n    reason: synthetic\n  - path: a.md\n    reason: synthetic\n",
		"duplicate":      "version: 1\nentries:\n  - path: a.md\n    reason: synthetic\n  - path: a.md\n    reason: synthetic\n",
		"two documents":  "version: 1\nentries: []\n---\nversion: 1\n",
		"unknown at top": "version: 1\nentries: []\nextra: true\n",
	} {
		if _, err := repocheck.ParsePrivacyExemptions([]byte(doc)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// The fixtures below are assembled from pieces so this file does not itself contain the values the scan looks for.
func TestPrivacyRules(t *testing.T) {
	home := "/" + "Users/"
	fakeAWS := "AKIA" + "ABCDEFGHIJKLMNOP"
	keyBlock := "-----BEGIN " + "PRIVATE KEY-----\n" + strings.Repeat("MIIEvQIBADANBgkqhkiG9w0BAQEFAASC", 2) + "\n-----END PRIVATE KEY-----\n"
	fsys := fstest.MapFS{
		"docs/placeholder.md": {Data: []byte("cd " + home + "you/games/example\nC:\\Users\\name\\game\nhttps://example.com/home/docs/\n")},
		"docs/personal.md":    {Data: []byte("intro\nrun from " + home + "alice/games/private\n")},
		"docs/windows.md":     {Data: []byte(`"C:\\` + `Users\\bob\\game"`)},
		".env":                {Data: []byte("TOKEN=x\n")},
		"sub/.DS_Store":       {Data: []byte("x")},
		"cfg/aws.yaml":        {Data: []byte("key: " + fakeAWS + "\n")},
		"keys/server.txt":     {Data: []byte(keyBlock)},
		"keys/fake.txt":       {Data: []byte("-----BEGIN " + "PRIVATE KEY-----\nFAKE-KEY\n-----END PRIVATE KEY-----\n")},
		"bin/blob":            {Data: []byte("\x00" + fakeAWS)},
	}
	names := slices.Sorted(maps.Keys(fsys))
	got, err := repocheck.ScanPrivacy(fsys, names)
	if err != nil {
		t.Fatal(err)
	}
	want := []repocheck.Finding{
		{Path: ".env", Rule: "private file", Match: ".env"},
		{Path: "cfg/aws.yaml", Line: 1, Rule: "AWS access key", Match: fakeAWS},
		{Path: "docs/personal.md", Line: 2, Rule: "personal path", Match: home + "alice/"},
		{Path: "docs/windows.md", Line: 1, Rule: "personal path", Match: `C:\\` + `Users\\bob\`},
		{Path: "keys/server.txt", Line: 1, Rule: "private key block", Match: keyBlock[:strings.Index(keyBlock, "\n-----END")]},
		{Path: "sub/.DS_Store", Rule: "private file", Match: ".DS_Store"},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("findings:\n%v\nwant:\n%v", got, want)
	}
}

// TestSecretRulesFindEveryShape gives each secret rule a text it matches, so the literal hints that let a rule skip a file never skip a real match. The samples are assembled from pieces so this file itself carries none of them.
func TestSecretRulesFindEveryShape(t *testing.T) {
	alnum := func(n int) string { return strings.Repeat("Ab1", n)[:n] }
	samples := []struct{ rule, text string }{
		{"AWS access key", "id: " + "AS" + "IA" + "ABCDEFGHIJKLMNOP\n"},
		{"GitHub token", "gh" + "s_" + alnum(36)},
		{"GitHub token", "github" + "_pat_" + alnum(60)},
		{"Anthropic API key", "sk-" + "ant-" + "admin01-" + alnum(80)},
		{"OpenAI API key", "sk-" + "proj-" + alnum(20) + "T3Blbk" + "FJ" + alnum(20)},
		{"Slack token", "xo" + "xp-" + alnum(10)},
		{"Google API key", "AI" + "za" + alnum(35)},
		{"Stripe live key", "rk" + "_live_" + alnum(24)},
		{"private key block", "-----BEGIN EC " + "PRIVATE KEY-----\n" + alnum(40)},
		{"secret assignment", "API" + "_KEY = \"" + alnum(32) + "\""},
		{"secret assignment", "Pass" + "Word: '" + alnum(32) + "'"},
		// Case-insensitive matching folds the long s (U+017F) into s and the Kelvin sign (U+212A) into k.
		{"secret assignment", "\u017Fecret" + "=\"" + alnum(32) + "\""},
		{"secret assignment", "api_" + "\u212Aey" + "=\"" + alnum(32) + "\""},
	}
	for _, s := range samples {
		got := repocheck.ScanText("sample.txt", []byte(s.text))
		if len(got) != 1 || got[0].Rule != s.rule {
			t.Errorf("ScanText(%q) = %v, want one %s finding", s.text, got, s.rule)
		}
		// A binary's non-ASCII bytes separate its printable runs, so only the ASCII samples are looked for there.
		if strings.ContainsFunc(s.text, func(r rune) bool { return r > 0x7e }) {
			continue
		}
		bin := repocheck.ScanBinary("sample.bin", []byte("\x00"+s.text+"\x00"))
		if len(bin) != 1 || bin[0].Rule != s.rule {
			t.Errorf("ScanBinary(%q) = %v, want one %s finding", s.text, bin, s.rule)
		}
	}
}

func TestPrivacyExemptionsArePinned(t *testing.T) {
	allowed := "/" + "Users/alex/"
	other := "/" + "Users/sam/"
	findings, err := repocheck.ScanPrivacy(fstest.MapFS{
		"docs/a.md": {Data: []byte(allowed + "game\n" + other + "game\n")},
		"docs/b.md": {Data: []byte(allowed + "game\n")},
	}, []string{"docs/a.md", "docs/b.md"})
	if err != nil {
		t.Fatal(err)
	}
	x := repocheck.Exemptions{Version: 1, Entries: []repocheck.Exemption{
		{Path: "docs/a.md", Pattern: allowed, Reason: "synthetic example"},
		{Path: "docs/c.md", Reason: "stale"},
	}}
	kept, unused := repocheck.ApplyPrivacyExemptions(findings, x)
	wantKept := []repocheck.Finding{
		{Path: "docs/a.md", Line: 2, Rule: "personal path", Match: other},
		{Path: "docs/b.md", Line: 1, Rule: "personal path", Match: allowed},
	}
	if !slices.Equal(kept, wantKept) {
		t.Errorf("kept %v, want %v", kept, wantKept)
	}
	if len(unused) != 1 || unused[0].Path != "docs/c.md" {
		t.Errorf("unused %v, want the docs/c.md entry", unused)
	}
}

func TestShippedFileRules(t *testing.T) {
	home := "/" + "home/"
	fakeAWS := "AKIA" + "ABCDEFGHIJKLMNOP"
	fsys := fstest.MapFS{
		"bin/editor":  {Data: []byte("\x7fELF\x00" + fakeAWS + "\x00" + home + "alice/src/main.go\x00")},
		"bin/link":    {Data: []byte(home + "bob"), Mode: fs.ModeSymlink},
		"bin/sibling": {Data: []byte("../lib/editor"), Mode: fs.ModeSymlink},
		"share/a.txt": {Data: []byte("x\n" + home + "carol/x\n")},
	}
	names := slices.Sorted(maps.Keys(fsys))
	got, coverage, err := repocheck.ScanShippedFiles(fsys, names)
	if err != nil {
		t.Fatal(err)
	}
	if want := (repocheck.Coverage{Text: 1, Binary: 1, Links: 2}); coverage != want {
		t.Errorf("coverage %+v, want %+v", coverage, want)
	}
	// The binary's AWS key is found by its byte offset; its home path is not, since only the secret rules run over binaries.
	want := []repocheck.Finding{
		{Path: "bin/editor", Rule: "AWS access key", Match: fakeAWS, Binary: true, Offset: 5},
		{Path: "bin/link", Rule: "personal path in link target", Match: home + "bob"},
		{Path: "share/a.txt", Line: 2, Rule: "personal path", Match: home + "carol/"},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("findings:\n%v\nwant:\n%v", got, want)
	}
	// The repository scan keeps skipping binaries and links.
	repo, err := repocheck.ScanPrivacy(fsys, names)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(repo, want[2:]) {
		t.Fatalf("repository findings:\n%v\nwant:\n%v", repo, want[2:])
	}
}
