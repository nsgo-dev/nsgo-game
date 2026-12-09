//go:build !js && !wasm

package launcher

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

func communityCachePath() string {
	base, err := os.UserCacheDir()
	if err != nil || base == "" {
		base = os.TempDir()
	}
	return filepath.Join(base, "nsgo-launcher", "awesome-nsgo-cache.json")
}

func readCommunityCache(cacheFile string) (CommunityCatalog, error) {
	raw, err := os.ReadFile(cacheFile)
	if err != nil {
		return CommunityCatalog{}, err
	}
	var cat CommunityCatalog
	if err := json.Unmarshal(raw, &cat); err != nil {
		return CommunityCatalog{}, err
	}
	if len(cat.Projects) == 0 {
		return CommunityCatalog{}, fmt.Errorf("empty cache")
	}
	return cat, nil
}

func writeCommunityCache(cacheFile string, cat CommunityCatalog) {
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

func fetchCommunityProjectsDesktop(cachedOnly bool) (CommunityCatalog, error) {
	cacheFile := communityCachePath()
	if cachedOnly {
		return readCommunityCache(cacheFile)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cat, err := fetchAwesomeNSGoCatalog(ctx, awesomeNSGoRawBase, awesomeNSGoAPIBase, awesomeNSGoSiteURL)
	if err != nil {
		// Fall back to stale disk cache if offline.
		if cached, cerr := readCommunityCache(cacheFile); cerr == nil && len(cached.Projects) > 0 {
			return cached, nil
		}
		return CommunityCatalog{}, err
	}
	writeCommunityCache(cacheFile, cat)
	return cat, nil
}

// fetchAwesomeNSGoCatalog fetches scores.json and every app entry from the yldm-tech/awesome-nsgo
// repository concurrently over HTTP/2 keep-alive without depending on rate-limited GitHub API calls.
func fetchAwesomeNSGoCatalog(ctx context.Context, rawBase, apiBase, siteBase string) (CommunityCatalog, error) {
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
	scoresRaw, err := getBytes(ctx, rawBase+"/scores.json")
	if err != nil {
		return CommunityCatalog{}, fmt.Errorf("fetch awesome-nsgo scores: %w", err)
	}
	var scores awesomeScoresFile
	if err := json.Unmarshal(scoresRaw, &scores); err != nil {
		return CommunityCatalog{}, fmt.Errorf("parse awesome-nsgo scores: %w", err)
	}

	slugSet := map[string]bool{}
	for key := range scores.Entries {
		if strings.HasPrefix(key, "app:") {
			slug := strings.TrimPrefix(key, "app:")
			if slug != "" {
				slugSet[slug] = true
			}
		}
	}

	// Best-effort listing from GitHub Contents API to pick up newly submitted apps not yet scored;
	// gracefully ignored if rate-limited or unreachable.
	if apiBase != "" {
		apiCtx, apiCancel := context.WithTimeout(ctx, 3*time.Second)
		if apiRaw, aerr := getBytes(apiCtx, apiBase); aerr == nil {
			var entries []struct {
				Name string `json:"name"`
			}
			if json.Unmarshal(apiRaw, &entries) == nil {
				for _, e := range entries {
					if strings.HasSuffix(e.Name, ".json") {
						slug := strings.TrimSuffix(e.Name, ".json")
						if slug != "" {
							slugSet[slug] = true
						}
					}
				}
			}
		}
		apiCancel()
	}

	slugs := make([]string, 0, len(slugSet))
	for s := range slugSet {
		slugs = append(slugs, s)
	}
	slices.Sort(slugs)

	const workers = 12
	jobs := make(chan string, len(slugs))
	for _, s := range slugs {
		jobs <- s
	}
	close(jobs)

	var (
		mu       sync.Mutex
		projects = make([]CommunityProject, 0, len(slugs))
		wg       sync.WaitGroup
	)
	wg.Add(workers)
	for range workers {
		go func() {
			defer wg.Done()
			for slug := range jobs {
				raw, ferr := getBytes(ctx, rawBase+"/apps/"+slug+".json")
				if ferr != nil {
					continue
				}
				var sc *awesomeScoreEntry
				if entry, ok := scores.Entries["app:"+slug]; ok {
					cp := entry
					sc = &cp
				}
				proj, perr := parseAwesomeAppJSON(raw, sc, siteBase)
				if perr != nil {
					continue
				}
				mu.Lock()
				projects = append(projects, proj)
				mu.Unlock()
			}
		}()
	}
	wg.Wait()

	if len(projects) == 0 {
		return CommunityCatalog{}, fmt.Errorf("no community projects parsed from awesome-nsgo")
	}

	return CommunityCatalog{
		Source:    "yldm-tech/awesome-nsgo",
		AsOf:      scores.AsOf,
		FetchedAt: time.Now().UTC(),
		Projects:  projects,
	}, nil
}
