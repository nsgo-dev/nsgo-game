//go:build !js && !wasm

package launcher

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"go.yaml.in/yaml/v3"
	"golang.org/x/mod/modfile"
)

var (
	knownAwesomeUISlugs = []string{
		"ai-logo",
		"nsgo-flag-icons",
		"nsgo-iconify",
		"nsgo-kubai-icons",
		"nsgo-ui",
		"workspaceui",
	}
	knownAwesomePluginSlugs = []string{
		"commitgraph",
		"datatable",
		"desktop",
		"diagram",
		"diff",
		"dock",
		"editor",
		"filepicker",
		"flow",
		"formula",
		"highlight",
		"i18n",
		"lucide",
		"microphone",
		"mobile",
		"nsgo-media",
		"nsgotest",
		"plot",
		"richeditor",
		"terminal",
		"textview",
		"toast",
		"tsx",
		"ui-chat",
		"updater",
		"widget",
	}
)

func componentsCachePath() string {
	base, err := os.UserCacheDir()
	if err != nil || base == "" {
		base = os.TempDir()
	}
	return filepath.Join(base, "nsgo-launcher", "nsgo-components-cache.json")
}

func readComponentsCache(cacheFile string) (ComponentsCatalog, error) {
	raw, err := os.ReadFile(cacheFile)
	if err != nil {
		return ComponentsCatalog{}, err
	}
	var cat ComponentsCatalog
	if err := json.Unmarshal(raw, &cat); err != nil {
		return ComponentsCatalog{}, err
	}
	if len(cat.Items) == 0 {
		return ComponentsCatalog{}, fmt.Errorf("empty components cache")
	}
	return cat, nil
}

func writeComponentsCache(cacheFile string, cat ComponentsCatalog) {
	if err := os.MkdirAll(filepath.Dir(cacheFile), 0o755); err != nil {
		return
	}
	raw, err := json.MarshalIndent(cat, "", "  ")
	if err != nil {
		return
	}
	tmp := cacheFile + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return
	}
	_ = os.Rename(tmp, cacheFile)
}

func fetchNSGoComponentsDesktop(cachedOnly bool) (ComponentsCatalog, error) {
	cacheFile := componentsCachePath()
	if cachedOnly {
		return readComponentsCache(cacheFile)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	// Discover any newly added official copyable components from local `nsgo add -list` (best-effort).
	copyables := defaultNSGoRegistryComponents()
	if live := discoverLiveNSGoRegistryComponents(ctx); len(live) > 0 {
		known := make(map[string]bool, len(copyables))
		for _, c := range copyables {
			known[c.Slug] = true
		}
		for _, c := range live {
			if !known[c.Slug] {
				copyables = append(copyables, c)
			}
		}
	}

	cat, err := fetchAwesomeNSGoComponentsCatalog(
		ctx,
		awesomeNSGoRawBase,
		awesomeNSGoUIAPIBase,
		awesomeNSGoPlugAPIBase,
		awesomeNSGoSiteURL,
		copyables,
	)
	if err != nil {
		if cached, cerr := readComponentsCache(cacheFile); cerr == nil && len(cached.Items) > 0 {
			return cached, nil
		}
		return ComponentsCatalog{
			Source:    "builtin-registry",
			FetchedAt: time.Now().UTC(),
			Items:     copyables,
		}, err
	}
	writeComponentsCache(cacheFile, cat)
	return cat, nil
}

func discoverLiveNSGoRegistryComponents(ctx context.Context) []NSGoComponent {
	cmdCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var cmd *exec.Cmd
	if hasNSGoToolInGoMod(".") {
		cmd = exec.CommandContext(cmdCtx, "go", "tool", "nsgo", "add", "-list")
	} else if bin := findGoToolBinary("nsgo"); bin != "" {
		cmd = exec.CommandContext(cmdCtx, bin, "add", "-list")
	} else {
		return nil
	}
	out, err := cmd.Output()
	if err != nil {
		return nil
	}
	return parseNSGoAddListOutput(string(out))
}

func fetchAwesomeNSGoComponentsCatalog(
	ctx context.Context,
	rawBase, uiAPIBase, plugAPIBase, siteBase string,
	copyables []NSGoComponent,
) (ComponentsCatalog, error) {
	client := &http.Client{
		Timeout: 15 * time.Second,
		Transport: &http.Transport{
			MaxIdleConns:        24,
			MaxIdleConnsPerHost: 16,
			IdleConnTimeout:     30 * time.Second,
		},
	}
	getBytes := func(reqCtx context.Context, url string) ([]byte, error) {
		req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, url, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", "NSGo-Launcher/0.1")
		if tok := githubAuthToken(); tok != "" && strings.Contains(url, "api.github.com") {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		resp, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("HTTP %d for %s", resp.StatusCode, url)
		}
		return io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	}

	rawBase = strings.TrimRight(rawBase, "/")
	var scores awesomeScoresFile
	if scoresRaw, err := getBytes(ctx, rawBase+"/scores.json"); err == nil {
		_ = json.Unmarshal(scoresRaw, &scores)
	}

	uiSlugSet := make(map[string]bool, len(knownAwesomeUISlugs))
	for _, s := range knownAwesomeUISlugs {
		uiSlugSet[s] = true
	}
	plugSlugSet := make(map[string]bool, len(knownAwesomePluginSlugs))
	for _, s := range knownAwesomePluginSlugs {
		plugSlugSet[s] = true
	}
	for key := range scores.Entries {
		if slug, ok := strings.CutPrefix(key, "ui:"); ok && slug != "" {
			uiSlugSet[slug] = true
		}
		if slug, ok := strings.CutPrefix(key, "plugin:"); ok && slug != "" {
			plugSlugSet[slug] = true
		}
	}

	// Best-effort GitHub Contents API listing to discover newly submitted UI kits or plugins.
	listDir := func(apiURL string, dest map[string]bool) {
		if apiURL == "" {
			return
		}
		apiCtx, apiCancel := context.WithTimeout(ctx, 3*time.Second)
		defer apiCancel()
		raw, err := getBytes(apiCtx, apiURL)
		if err != nil {
			return
		}
		var entries []struct {
			Name string `json:"name"`
		}
		if json.Unmarshal(raw, &entries) != nil {
			return
		}
		for _, e := range entries {
			if slug, ok := strings.CutSuffix(e.Name, ".json"); ok && slug != "" {
				dest[slug] = true
			}
		}
	}
	listDir(uiAPIBase, uiSlugSet)
	listDir(plugAPIBase, plugSlugSet)

	type fetchJob struct {
		kind string // "ui" or "plugin"
		slug string
	}
	var allJobs []fetchJob
	uiSlugs := make([]string, 0, len(uiSlugSet))
	for s := range uiSlugSet {
		uiSlugs = append(uiSlugs, s)
	}
	slices.Sort(uiSlugs)
	for _, s := range uiSlugs {
		allJobs = append(allJobs, fetchJob{kind: "ui", slug: s})
	}
	plugSlugs := make([]string, 0, len(plugSlugSet))
	for s := range plugSlugSet {
		plugSlugs = append(plugSlugs, s)
	}
	slices.Sort(plugSlugs)
	for _, s := range plugSlugs {
		allJobs = append(allJobs, fetchJob{kind: "plugin", slug: s})
	}

	jobsCh := make(chan fetchJob, len(allJobs))
	for _, j := range allJobs {
		jobsCh <- j
	}
	close(jobsCh)

	var (
		mu      sync.Mutex
		uiKits  = make([]NSGoComponent, 0, len(uiSlugs))
		modules = make([]NSGoComponent, 0, len(plugSlugs))
		wg      sync.WaitGroup
	)
	const workers = 12
	wg.Add(workers)
	for range workers {
		go func() {
			defer wg.Done()
			for j := range jobsCh {
				if j.kind == "ui" {
					raw, err := getBytes(ctx, rawBase+"/ui/"+j.slug+".json")
					if err != nil {
						continue
					}
					var sc *awesomeScoreEntry
					if entry, ok := scores.Entries["ui:"+j.slug]; ok {
						cp := entry
						sc = &cp
					}
					item, err := parseAwesomeUIJSON(raw, sc, siteBase)
					if err != nil {
						continue
					}
					mu.Lock()
					uiKits = append(uiKits, item)
					mu.Unlock()
				} else {
					raw, err := getBytes(ctx, rawBase+"/plugins/"+j.slug+".json")
					if err != nil {
						continue
					}
					var sc *awesomeScoreEntry
					if entry, ok := scores.Entries["plugin:"+j.slug]; ok {
						cp := entry
						sc = &cp
					}
					item, err := parseAwesomePluginJSON(raw, sc)
					if err != nil {
						continue
					}
					mu.Lock()
					modules = append(modules, item)
					mu.Unlock()
				}
			}
		}()
	}
	wg.Wait()

	if len(uiKits) == 0 && len(modules) == 0 {
		return ComponentsCatalog{}, fmt.Errorf("no UI kits or modules loaded from awesome-nsgo")
	}

	items := mergeNSGoComponents(copyables, uiKits, modules)
	return ComponentsCatalog{
		Source:    "nsgo-registry + yldm-tech/awesome-nsgo",
		AsOf:      scores.AsOf,
		FetchedAt: time.Now().UTC(),
		Items:     items,
	}, nil
}

type nsgoCopyRecordYAML struct {
	Version       int      `yaml:"version"`
	Module        string   `yaml:"module"`
	ModuleVersion string   `yaml:"module_version"`
	Component     string   `yaml:"component"`
	Tests         bool     `yaml:"tests"`
	Files         []string `yaml:"files"`
	Generated     []string `yaml:"generated,omitempty"`
}

// inspectProjectComponentsDesktop scans a project directory for copied NSGo components
// (`nsgo-copy.yaml`) and external Go module dependencies (`go.mod` require lines).
func inspectProjectComponentsDesktop(projectDir string) map[string]InstalledComponentInfo {
	dir := expandHome(projectDir)
	if dir == "" {
		return nil
	}
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return nil
	}

	result := make(map[string]InstalledComponentInfo)

	// 1. Scan go.mod require entries.
	if modBytes, err := os.ReadFile(filepath.Join(dir, "go.mod")); err == nil {
		if mf, perr := modfile.Parse("go.mod", modBytes, nil); perr == nil {
			for _, req := range mf.Require {
				if req.Mod.Path == "" {
					continue
				}
				result[req.Mod.Path] = InstalledComponentInfo{
					Key:      req.Mod.Path,
					Copyable: false,
					Version:  req.Mod.Version,
				}
			}
		}
	}

	// 2. Walk project tree for nsgo-copy.yaml records written by `nsgo add`.
	skipDirs := map[string]bool{
		".git":         true,
		".nsgo":        true,
		"node_modules": true,
		"vendor":       true,
		"dist":         true,
		"out":          true,
		"build":        true,
	}
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if d.IsDir() {
			if path != dir && skipDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Name() != "nsgo-copy.yaml" {
			return nil
		}
		raw, rerr := os.ReadFile(path)
		if rerr != nil {
			return nil
		}
		var rec nsgoCopyRecordYAML
		if yerr := yaml.Unmarshal(raw, &rec); yerr != nil || rec.Component == "" {
			return nil
		}
		compDir := filepath.Dir(path)
		relDir, rerr := filepath.Rel(dir, compDir)
		if rerr != nil {
			relDir = compDir
		}
		result[rec.Component] = InstalledComponentInfo{
			Key:       rec.Component,
			Copyable:  true,
			Version:   rec.ModuleVersion,
			RelDir:    filepath.ToSlash(relDir),
			AbsDir:    compDir,
			FileCount: len(rec.Files),
		}
		return nil
	})

	return result
}

func runNSGoComponentOpDesktop(projectDir, op, spec string, logf func(LogLevel, string)) error {
	dir := expandHome(projectDir)
	if _, err := os.Stat(dir); err != nil {
		return fmt.Errorf("project directory not found (%s): %w", projectDir, err)
	}
	var nsgoArgs []string
	switch op {
	case "add":
		if strings.TrimSpace(spec) == "" {
			return fmt.Errorf("add requires a component or module spec")
		}
		nsgoArgs = []string{"add", "-y", spec}
	case "remove":
		if strings.TrimSpace(spec) == "" {
			return fmt.Errorf("remove requires a module path")
		}
		nsgoArgs = []string{"remove", "-y", spec}
	case "diff":
		nsgoArgs = []string{"diff"}
		if strings.TrimSpace(spec) != "" {
			nsgoArgs = append(nsgoArgs, spec)
		}
	default:
		return fmt.Errorf("unsupported nsgo component op %q", op)
	}

	var cmd *exec.Cmd
	if hasNSGoToolInGoMod(dir) {
		args := append([]string{"tool", "nsgo"}, nsgoArgs...)
		cmd = exec.Command("go", args...)
	} else if bin := findGoToolBinary("nsgo"); bin != "" {
		cmd = exec.Command(bin, nsgoArgs...)
	} else {
		args := append([]string{"run", "github.com/nsgo-dev/nsgo/cmd/nsgo@v0.5.0"}, nsgoArgs...)
		cmd = exec.Command("go", args...)
	}
	cmd.Dir = dir
	return streamCommand(cmd, logf)
}

func componentReadmeCachePath(slug string) string {
	base, err := os.UserCacheDir()
	if err != nil || base == "" {
		base = os.TempDir()
	}
	safe := strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			return r
		}
		return '_'
	}, slug)
	if safe == "" {
		safe = "component"
	}
	return filepath.Join(base, "nsgo-launcher", "component-readmes", safe+".md")
}

// fetchGitHubReadme downloads a repository's README.md from rawBase (trying main then master).
func fetchGitHubReadme(ctx context.Context, rawBase, repo string) (string, error) {
	repo = strings.Trim(strings.TrimSpace(repo), "/")
	if repo == "" || !strings.Contains(repo, "/") {
		return "", fmt.Errorf("invalid github repo %q", repo)
	}
	rawBase = strings.TrimRight(rawBase, "/")
	client := &http.Client{Timeout: 8 * time.Second}
	branches := []string{"main", "master"}
	var lastErr error
	for _, br := range branches {
		u := fmt.Sprintf("%s/%s/%s/README.md", rawBase, repo, br)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			lastErr = err
			continue
		}
		req.Header.Set("User-Agent", "NSGo-Launcher/0.1")
		resp, err := client.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		body, rerr := io.ReadAll(io.LimitReader(resp.Body, 512<<10))
		resp.Body.Close()
		if resp.StatusCode == http.StatusOK && rerr == nil && len(strings.TrimSpace(string(body))) > 20 {
			return string(body), nil
		}
		lastErr = fmt.Errorf("HTTP %d for %s", resp.StatusCode, u)
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("README.md not found for %s", repo)
	}
	return "", lastErr
}

// fetchComponentReadmeDesktop returns a Markdown README for comp.
// External GitHub repositories fetch their live README.md (with plain-text disk cache fallback),
// while official NSGo SDK components return their curated bilingual README immediately.
func fetchComponentReadmeDesktop(comp NSGoComponent, lang Language) (string, string, error) {
	repo := strings.TrimSpace(comp.Repo)
	if repo != "" && !strings.EqualFold(repo, "nsgo-dev/nsgo") {
		cacheFile := componentReadmeCachePath(comp.Slug)
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		if md, err := fetchGitHubReadme(ctx, "https://raw.githubusercontent.com", repo); err == nil {
			if err := os.MkdirAll(filepath.Dir(cacheFile), 0o755); err == nil {
				_ = os.WriteFile(cacheFile, []byte(md), 0o644)
			}
			return md, "github.com/" + repo + "/README.md", nil
		}
		if cached, err := os.ReadFile(cacheFile); err == nil && len(strings.TrimSpace(string(cached))) > 20 {
			return string(cached), "github.com/" + repo + "/README.md", nil
		}
	}
	return componentDefaultReadme(comp, lang), "NSGo SDK · README.md", nil
}
