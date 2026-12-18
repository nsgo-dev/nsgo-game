package repocheck_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

var (
	pendingIssuePhrasePattern = regexp.MustCompile(`(?i)\btracked in\b|\bwill live in\b|\buntil\b[^\n.]*\blands?\b|跟踪于|中跟踪|在那之前|落地前`)
	gitHubIssueLinkPattern    = regexp.MustCompile(`https://github\.com/(nsgo-dev)/(nsgo-game|nsgo)/issues/([0-9]+)`)
)

type gitHubIssue struct {
	owner      string
	repository string
	number     int
}

type pendingIssueLink struct {
	path  string
	line  int
	issue gitHubIssue
}

func (i gitHubIssue) String() string {
	return fmt.Sprintf("%s/%s#%d", i.owner, i.repository, i.number)
}

func findPendingIssueLinks(root string) ([]pendingIssueLink, error) {
	var links []pendingIssueLink
	for _, language := range []string{"en", "zh"} {
		dir := filepath.Join(root, "docs", "public", language)
		if _, err := os.Stat(dir); os.IsNotExist(err) {
			continue
		}
		err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() || filepath.Ext(path) != ".md" {
				return nil
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			fenced := false
			for index, line := range strings.Split(string(data), "\n") {
				trimmed := strings.TrimSpace(line)
				if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
					fenced = !fenced
					continue
				}
				if fenced || !pendingIssuePhrasePattern.MatchString(line) {
					continue
				}
				for _, match := range gitHubIssueLinkPattern.FindAllStringSubmatch(line, -1) {
					number, err := strconv.Atoi(match[3])
					if err != nil {
						return fmt.Errorf("%s:%d: %w", rel, index+1, err)
					}
					links = append(links, pendingIssueLink{
						path: filepath.ToSlash(rel),
						line: index + 1,
						issue: gitHubIssue{
							owner:      match[1],
							repository: match[2],
							number:     number,
						},
					})
				}
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return links, nil
}

func closedPendingIssueProblems(links []pendingIssueLink, states map[gitHubIssue]string) []string {
	var problems []string
	for _, link := range links {
		if states[link.issue] == "CLOSED" {
			problems = append(problems, fmt.Sprintf("%s:%d: %s is closed but described as pending", link.path, link.line, link.issue))
		}
	}
	return problems
}

func fetchGitHubIssueStates(ctx context.Context, client *http.Client, endpoint, token, owner, repository string, issues []gitHubIssue) (map[gitHubIssue]string, error) {
	var query strings.Builder
	query.WriteString("query {\n")
	fmt.Fprintf(&query, "  repository(owner: %s, name: %s) {\n", strconv.Quote(owner), strconv.Quote(repository))
	for _, issue := range issues {
		fmt.Fprintf(&query, "    i%d: issue(number: %d) { state }\n", issue.number, issue.number)
	}
	query.WriteString("  }\n}\n")
	body, err := json.Marshal(map[string]string{"query": query.String()})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		message, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("GitHub GraphQL returned %s: %s", resp.Status, strings.TrimSpace(string(message)))
	}
	var result struct {
		Data struct {
			Repository map[string]struct {
				State string `json:"state"`
			} `json:"repository"`
		} `json:"data"`
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, err
	}
	if len(result.Errors) != 0 {
		messages := make([]string, len(result.Errors))
		for i, apiErr := range result.Errors {
			messages[i] = apiErr.Message
		}
		return nil, fmt.Errorf("GitHub GraphQL: %s", strings.Join(messages, "; "))
	}
	states := make(map[gitHubIssue]string, len(issues))
	for _, issue := range issues {
		entry, ok := result.Data.Repository[fmt.Sprintf("i%d", issue.number)]
		if !ok || entry.State == "" {
			return nil, fmt.Errorf("GitHub GraphQL returned no state for %s", issue)
		}
		states[issue] = entry.State
	}
	return states, nil
}

func TestPendingIssueLinkScan(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "docs", "public", "en")
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
	markdown := strings.Join([]string{
		"Implemented in [#12](https://github.com/nsgo-dev/nsgo-game/issues/12).",
		"Future work is tracked in [#13](https://github.com/nsgo-dev/nsgo-game/issues/13).",
		"等待 [#14](https://github.com/nsgo-dev/nsgo/issues/14) 落地前使用兼容层。",
		"```md",
		"tracked in [#15](https://github.com/nsgo-dev/nsgo-game/issues/15)",
		"```",
	}, "\n")
	if err := os.WriteFile(filepath.Join(path, "guide.md"), []byte(markdown), 0o644); err != nil {
		t.Fatal(err)
	}
	links, err := findPendingIssueLinks(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(links) != 2 || links[0].issue.number != 13 || links[1].issue.number != 14 {
		t.Fatalf("links = %+v, want issues 13 and 14 only", links)
	}
	problems := closedPendingIssueProblems(links, map[gitHubIssue]string{
		links[0].issue: "CLOSED",
		links[1].issue: "OPEN",
	})
	if len(problems) != 1 || !strings.Contains(problems[0], "docs/public/en/guide.md:2: nsgo-dev/nsgo-game#13 is closed") {
		t.Fatalf("problems = %v", problems)
	}
}

func TestFetchGitHubIssueStates(t *testing.T) {
	issues := []gitHubIssue{{owner: "nsgo-dev", repository: "nsgo-game", number: 3}, {owner: "nsgo-dev", repository: "nsgo-game", number: 1671}}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-token" {
			t.Errorf("Authorization = %q", r.Header.Get("Authorization"))
		}
		var request map[string]string
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Error(err)
		}
		for _, fragment := range []string{`repository(owner: "nsgo-dev", name: "nsgo-game")`, "i3: issue(number: 3)", "i1671: issue(number: 1671)"} {
			if !strings.Contains(request["query"], fragment) {
				t.Errorf("query misses %q: %s", fragment, request["query"])
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"data":{"repository":{"i3":{"state":"CLOSED"},"i1671":{"state":"OPEN"}}}}`)
	}))
	defer server.Close()

	states, err := fetchGitHubIssueStates(context.Background(), server.Client(), server.URL, "test-token", "nsgo-dev", "nsgo-game", issues)
	if err != nil {
		t.Fatal(err)
	}
	if states[issues[0]] != "CLOSED" || states[issues[1]] != "OPEN" {
		t.Fatalf("states = %v", states)
	}
}

func TestDocsDoNotDescribeClosedIssuesAsPending(t *testing.T) {
	links, err := findPendingIssueLinks(".")
	if err != nil {
		t.Fatal(err)
	}
	if len(links) == 0 {
		t.Fatal("found no pending issue links; the scan is broken")
	}
	inputGuides := map[string]bool{
		"docs/public/en/getting-started.md": true,
		"docs/public/en/from-unity.md":      true,
		"docs/public/en/from-godot.md":      true,
		"docs/public/en/from-ebitengine.md": true,
		"docs/public/zh/getting-started.md": true,
		"docs/public/zh/from-unity.md":      true,
		"docs/public/zh/from-godot.md":      true,
		"docs/public/zh/from-ebitengine.md": true,
	}
	for path := range inputGuides {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("input guide %s: %v", path, err)
		}
	}
	links = slices.DeleteFunc(links, func(link pendingIssueLink) bool { return !inputGuides[link.path] })
	if len(links) == 0 {
		return
	}
	if os.Getenv("GAME_CHECK_ISSUE_LINKS") != "1" {
		t.Skip("set GAME_CHECK_ISSUE_LINKS=1 and GITHUB_TOKEN to check issue states")
	}
	token := os.Getenv("GITHUB_TOKEN")
	if token == "" {
		t.Fatal("GITHUB_TOKEN is required when GAME_CHECK_ISSUE_LINKS=1")
	}

	groups := map[gitHubIssue][]gitHubIssue{}
	for _, link := range links {
		key := gitHubIssue{owner: link.issue.owner, repository: link.issue.repository}
		if !slices.Contains(groups[key], link.issue) {
			groups[key] = append(groups[key], link.issue)
		}
	}
	keys := make([]gitHubIssue, 0, len(groups))
	for key := range groups {
		keys = append(keys, key)
	}
	slices.SortFunc(keys, func(a, b gitHubIssue) int {
		if c := strings.Compare(a.owner, b.owner); c != 0 {
			return c
		}
		return strings.Compare(a.repository, b.repository)
	})

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	states := map[gitHubIssue]string{}
	client := &http.Client{Timeout: 15 * time.Second}
	for _, key := range keys {
		issues := groups[key]
		slices.SortFunc(issues, func(a, b gitHubIssue) int { return a.number - b.number })
		groupStates, err := fetchGitHubIssueStates(ctx, client, "https://api.github.com/graphql", token, key.owner, key.repository, issues)
		if err != nil {
			t.Fatalf("query %s/%s issue states: %v", key.owner, key.repository, err)
		}
		for issue, state := range groupStates {
			states[issue] = state
		}
	}
	for _, problem := range closedPendingIssueProblems(links, states) {
		t.Error(problem)
	}
}
