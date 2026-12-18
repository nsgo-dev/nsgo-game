package releaseplan

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/storecapture"
)

// ReadinessIDStoreTitle and ReadinessIDStoreMedia identify the store listing readiness warnings
// shared between `game release` and the editor's Build and Release screen.
const (
	ReadinessIDStoreTitle = "store_title"
	ReadinessIDStoreMedia = "store_media"
)

// defaultTemplateTitles lists the game.yaml names shipped by bundled project templates plus
// generic untitled placeholders that should be replaced before publishing to a store.
var defaultTemplateTitles = map[string]bool{
	"starter game":      true,
	"platformer game":   true,
	"metroidvania game": true,
	"shmup game":        true,
	"roguelike game":    true,
	"fighting game":     true,
	"racing game":       true,
	"co-op game":        true,
	"action adventure":  true,
	"tap2d":             true,
	"hearthkeeper":      true,
	"gem garden":        true,
	"market garden":     true,
	"suit ladders":      true,
	"lantern crossing":  true,
	"bramble gate":      true,
	"shardfront":        true,
	"pulse lanes":       true,
	"spark slide":       true,
	"topple yard":       true,
	"relay yard":        true,
	"hollowbrook":       true,
	"thistle acre":      true,
	"comet catch":       true,
	"score league":      true,
	"versus duel":       true,
	"my game":           true,
	"untitled game":     true,
}

type gameTitleHead struct {
	Name   string `yaml:"name"`
	Window struct {
		Title string `yaml:"title"`
	} `yaml:"window"`
	Origin *project.Origin `yaml:"origin"`
}

type listingLocaleFile struct {
	AppStore struct {
		Screenshots map[string][]string `yaml:"screenshots"`
	} `yaml:"app_store"`
	GooglePlay struct {
		Screenshots    map[string][]string `yaml:"screenshots"`
		FeatureGraphic string              `yaml:"feature_graphic"`
		Icon           string              `yaml:"icon"`
	} `yaml:"google_play"`
}

// CheckStoreReadiness inspects the project at dir for store-listing readiness warnings:
// whether game.yaml still uses a template default title, and whether store/capture.yaml or
// store/<locale>/listing.yaml media are missing, do not match the plan, or still use template placeholders.
// Pass platform ("ios", "android", "web", etc.) to scope store checks, or "" to check every destination.
func CheckStoreReadiness(platform, dir string, f *project.File) []ReadinessItem {
	return checkStoreReadiness(platform, dir, f, true)
}

// CheckStoreReadinessForPlan checks store readiness for a resolved release Plan: it always warns on
// a template default title or broken/missing/placeholder files when store/capture.yaml or store/listing.yaml
// is present, and warns on completely absent store media whenever the release targets a store destination
// (channel "store", or iOS, Android, mini program or mini game targets).
func CheckStoreReadinessForPlan(dir string, f *project.File, p *Plan) []ReadinessItem {
	return checkStoreReadiness("", dir, f, planHasStoreDestination(p))
}

func planHasStoreDestination(p *Plan) bool {
	if p == nil {
		return true
	}
	for i := 0; i+1 < len(p.Args); i++ {
		if p.Args[i] == "-channel" && strings.EqualFold(strings.TrimSpace(p.Args[i+1]), "store") {
			return true
		}
	}
	for _, t := range p.Targets {
		switch PlatformOf(t) {
		case "ios", "android", "miniprogram", "minigame":
			return true
		}
	}
	return false
}

func checkStoreReadiness(platform, dir string, f *project.File, warnWhenUnconfigured bool) []ReadinessItem {
	var items []ReadinessItem
	if titleItem, warn := inspectDefaultTitle(dir, f); warn {
		items = append(items, titleItem)
	}
	if dir != "" {
		if mediaItem, warn := inspectStoreMedia(platform, dir, warnWhenUnconfigured); warn {
			items = append(items, mediaItem)
		}
	}
	return items
}

func inspectDefaultTitle(dir string, f *project.File) (ReadinessItem, bool) {
	var name, windowTitle string
	var origin *project.Origin
	if f != nil {
		name = strings.TrimSpace(f.Name)
		windowTitle = strings.TrimSpace(f.Window.Title)
		origin = f.Origin
	}
	if name == "" && windowTitle == "" && dir != "" {
		if data, err := os.ReadFile(filepath.Join(dir, project.FileName)); err == nil {
			var head gameTitleHead
			if yaml.Unmarshal(data, &head) == nil {
				name = strings.TrimSpace(head.Name)
				windowTitle = strings.TrimSpace(head.Window.Title)
				if origin == nil {
					origin = head.Origin
				}
			}
		}
	}
	if origin != nil && slices.Contains(origin.Keep, "name") {
		return ReadinessItem{}, false
	}
	if name != "" && defaultTemplateTitles[strings.ToLower(name)] {
		return ReadinessItem{
			ID:             ReadinessIDStoreTitle,
			Label:          "Game title",
			Detail:         fmt.Sprintf("game.yaml title %q is still a template default; replace it with your game's title before publishing", name),
			Status:         ReadinessWarn,
			ActionLabel:    "Edit game.yaml",
			RequiresPerson: true,
		}, true
	}
	if windowTitle != "" && defaultTemplateTitles[strings.ToLower(windowTitle)] {
		return ReadinessItem{
			ID:             ReadinessIDStoreTitle,
			Label:          "Game title",
			Detail:         fmt.Sprintf("game.yaml window.title %q is still a template default; replace it before publishing", windowTitle),
			Status:         ReadinessWarn,
			ActionLabel:    "Edit game.yaml",
			RequiresPerson: true,
		}, true
	}
	return ReadinessItem{}, false
}

func inspectStoreMedia(platform, dir string, warnWhenUnconfigured bool) (ReadinessItem, bool) {
	planPath := filepath.Join(dir, filepath.FromSlash(storecapture.DefaultPlanPath))
	mediaDir := filepath.Join(dir, filepath.FromSlash(storecapture.DefaultMediaDir))
	listingsDir := filepath.Join(dir, "store")
	listingsManifest := filepath.Join(listingsDir, "listing.yaml")

	_, planStatErr := os.Stat(planPath)
	hasPlan := planStatErr == nil
	_, listingStatErr := os.Stat(listingsManifest)
	hasListings := listingStatErr == nil

	if !hasPlan && !hasListings {
		if !warnWhenUnconfigured {
			return ReadinessItem{}, false
		}
		return ReadinessItem{
			ID:             ReadinessIDStoreMedia,
			Label:          "Store media",
			Detail:         "no store/capture.yaml or store listing media found; add store/capture.yaml and run game capture before publishing",
			Status:         ReadinessWarn,
			ActionLabel:    "Capture store media",
			AgentCanHandle: true,
		}, true
	}

	var problems []string
	plannedFiles := map[string]bool{}

	if hasPlan {
		plan, err := storecapture.LoadFile(planPath)
		if err != nil {
			problems = append(problems, fmt.Sprintf("invalid %s: %v", storecapture.DefaultPlanPath, err))
		} else {
			for _, img := range plan.Images() {
				abs := filepath.Clean(filepath.Join(mediaDir, filepath.FromSlash(img.Path)))
				plannedFiles[abs] = true
			}
			if checkErr := storecapture.Check(*plan, dir, mediaDir); checkErr != nil {
				problems = append(problems, compactCheckError(checkErr))
			} else {
				var placeholders []string
				for _, img := range plan.Images() {
					abs := filepath.Join(mediaDir, filepath.FromSlash(img.Path))
					if isPlaceholderImage(abs) {
						placeholders = append(placeholders, img.Path)
					}
				}
				if len(placeholders) > 0 {
					problems = append(problems, fmt.Sprintf("capture media still uses template placeholder(s): %s", strings.Join(placeholders, ", ")))
				}
			}
		}
	}

	if hasListings {
		problems = append(problems, inspectListingsMedia(platform, dir, listingsDir, mediaDir, hasPlan, plannedFiles)...)
	}

	if len(problems) == 0 {
		return ReadinessItem{}, false
	}
	return ReadinessItem{
		ID:             ReadinessIDStoreMedia,
		Label:          "Store media",
		Detail:         strings.Join(problems, "; "),
		Status:         ReadinessWarn,
		ActionLabel:    "Capture store media",
		AgentCanHandle: true,
	}, true
}

func compactCheckError(err error) string {
	lines := strings.Split(strings.TrimSpace(err.Error()), "\n")
	if len(lines) <= 2 {
		return strings.Join(lines, "; ")
	}
	return fmt.Sprintf("%s; %s (+%d more)", lines[0], lines[1], len(lines)-2)
}

func inspectListingsMedia(platform, projectDir, listingsDir, mediaDir string, hasPlan bool, plannedFiles map[string]bool) []string {
	entries, err := os.ReadDir(listingsDir)
	if err != nil {
		return []string{fmt.Sprintf("could not read store listings: %v", err)}
	}
	wantAppStore := platform == "" || platform == "ios" || platform == "macos"
	wantPlay := platform == "" || platform == "android"

	var localeDirs []string
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		if _, err := os.Stat(filepath.Join(listingsDir, e.Name(), "listing.yaml")); err == nil {
			localeDirs = append(localeDirs, e.Name())
		}
	}
	sort.Strings(localeDirs)
	if len(localeDirs) == 0 {
		return []string{"store/listing.yaml has no locale directories with listing.yaml"}
	}

	var problems []string
	appStoreShots := 0
	playShots := 0
	cleanProjectDir := filepath.Clean(projectDir)
	cleanMediaDir := filepath.Clean(mediaDir)

	checkListingFile := func(locale, kind, relPath string) {
		relPath = strings.TrimSpace(relPath)
		if relPath == "" {
			return
		}
		if filepath.IsAbs(relPath) || strings.HasPrefix(relPath, "/") || strings.ContainsAny(relPath, `\:`) {
			problems = append(problems, fmt.Sprintf("%s %s path %s must be a relative slash-separated path inside the project", locale, kind, relPath))
			return
		}
		abs := filepath.Clean(filepath.Join(listingsDir, locale, filepath.FromSlash(relPath)))
		if !isInsideDir(abs, cleanProjectDir) {
			problems = append(problems, fmt.Sprintf("%s %s path %s escapes the project directory", locale, kind, relPath))
			return
		}
		info, statErr := os.Stat(abs)
		if statErr != nil || info.IsDir() || info.Size() == 0 {
			problems = append(problems, fmt.Sprintf("%s %s missing %s", locale, kind, relPath))
			return
		}
		if isPlaceholderImage(abs) {
			problems = append(problems, fmt.Sprintf("%s %s %s is still a template placeholder", locale, kind, relPath))
		}
		if hasPlan && isInsideDir(abs, cleanMediaDir) && !plannedFiles[abs] {
			problems = append(problems, fmt.Sprintf("%s %s %s does not match store/capture.yaml", locale, kind, relPath))
		}
	}

	for _, locale := range localeDirs {
		raw, err := os.ReadFile(filepath.Join(listingsDir, locale, "listing.yaml"))
		if err != nil {
			problems = append(problems, fmt.Sprintf("%s/listing.yaml: %v", locale, err))
			continue
		}
		var lf listingLocaleFile
		if err := yaml.Unmarshal(raw, &lf); err != nil {
			problems = append(problems, fmt.Sprintf("%s/listing.yaml: %v", locale, err))
			continue
		}
		if wantAppStore {
			keys := make([]string, 0, len(lf.AppStore.Screenshots))
			for k := range lf.AppStore.Screenshots {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				for _, p := range lf.AppStore.Screenshots[k] {
					appStoreShots++
					checkListingFile(locale, "app_store.screenshots["+k+"]", p)
				}
			}
		}
		if wantPlay {
			keys := make([]string, 0, len(lf.GooglePlay.Screenshots))
			for k := range lf.GooglePlay.Screenshots {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				for _, p := range lf.GooglePlay.Screenshots[k] {
					playShots++
					checkListingFile(locale, "google_play.screenshots["+k+"]", p)
				}
			}
			if lf.GooglePlay.FeatureGraphic != "" {
				checkListingFile(locale, "google_play.feature_graphic", lf.GooglePlay.FeatureGraphic)
			}
			if lf.GooglePlay.Icon != "" {
				checkListingFile(locale, "google_play.icon", lf.GooglePlay.Icon)
			}
		}
	}

	if wantAppStore && appStoreShots == 0 && platform != "" {
		problems = append(problems, "App Store listing has no screenshots")
	}
	if wantPlay && playShots == 0 && platform != "" {
		problems = append(problems, "Google Play listing has no screenshots")
	}
	if platform == "" && appStoreShots == 0 && playShots == 0 {
		problems = append(problems, "store listings reference no screenshots")
	}
	return problems
}

func isInsideDir(path, dir string) bool {
	rel, err := filepath.Rel(dir, path)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// placeholderPNGDigests holds the SHA-256 digests of the embedded PNGs in pkg/placeholder/pack.
// Keeping the digests here avoids linking pkg/placeholder's 476 KB embedded pack into cmd/game and pkg/editor;
// TestPlaceholderPNGDigestsMatchPack verifies this table matches placeholder.FS().
var placeholderPNGDigests = [10][32]byte{
	// fonts/pixel.png
	{0x44, 0x44, 0xfb, 0x85, 0xd9, 0xcc, 0x1c, 0x0a, 0xc7, 0x20, 0x41, 0xab, 0x60, 0x8c, 0x84, 0xaa, 0x2e, 0x0a, 0xa8, 0xe1, 0xc7, 0x9c, 0x9c, 0xce, 0x01, 0x16, 0xb3, 0x4b, 0xd0, 0x58, 0xeb, 0xeb},
	// prompts/glyphs.png
	{0x7b, 0x68, 0xcd, 0x97, 0x12, 0x98, 0x2b, 0xcd, 0x6f, 0x54, 0x05, 0x09, 0x76, 0x3f, 0xcd, 0xb1, 0x20, 0x13, 0xed, 0xd3, 0x36, 0x3a, 0xa3, 0xb7, 0xc2, 0xca, 0x93, 0xe0, 0x14, 0x88, 0x45, 0xc0},
	// sprites/bat.png
	{0x4c, 0xb1, 0x2d, 0x72, 0x30, 0x64, 0x08, 0x89, 0x84, 0x92, 0xfd, 0xbd, 0x9c, 0xb1, 0x16, 0x10, 0x56, 0x13, 0x3e, 0x7e, 0x53, 0x9b, 0xb9, 0xee, 0x8e, 0xa2, 0xd5, 0xb3, 0x6c, 0x88, 0xce, 0xd8},
	// sprites/coin.png
	{0xcc, 0xb3, 0xf0, 0x96, 0x43, 0x3b, 0xfa, 0x4e, 0xa2, 0xd3, 0xe1, 0xcb, 0x5b, 0x10, 0x6f, 0x50, 0xf9, 0xaa, 0x2f, 0x47, 0x6f, 0x65, 0xa3, 0xe3, 0x5b, 0x5b, 0x95, 0x8d, 0x3e, 0x5a, 0x60, 0x19},
	// sprites/effects.png
	{0x26, 0x69, 0xea, 0x41, 0x01, 0x90, 0x06, 0x9d, 0x0f, 0x1b, 0x61, 0x64, 0xe0, 0x7a, 0xc8, 0x7b, 0x0f, 0x76, 0xac, 0x5b, 0x16, 0x92, 0xa1, 0xa5, 0x2d, 0x38, 0xf0, 0x79, 0xcf, 0x37, 0x65, 0x66},
	// sprites/items.png
	{0x12, 0x0c, 0x2b, 0x8b, 0x06, 0xa9, 0x46, 0x6f, 0xe3, 0x01, 0x12, 0x0f, 0xc8, 0xf0, 0x9a, 0x8b, 0xd6, 0xe9, 0xf8, 0xef, 0xeb, 0xe4, 0x99, 0x30, 0xfe, 0x2b, 0xbb, 0x4b, 0x63, 0x25, 0xcf, 0xc7},
	// sprites/player.png
	{0xad, 0xe9, 0x00, 0x59, 0x23, 0xc6, 0x8b, 0x24, 0x61, 0xf3, 0xd8, 0xc2, 0x40, 0xc5, 0x2c, 0x47, 0xba, 0xab, 0x8b, 0x4c, 0x5c, 0x94, 0xc2, 0x7a, 0xf4, 0xe9, 0x58, 0xc6, 0xff, 0xa5, 0x4d, 0x5d},
	// sprites/slime.png
	{0xa3, 0x9e, 0x79, 0x3b, 0xc3, 0xd3, 0xc4, 0x59, 0x9a, 0xf1, 0x3d, 0x34, 0xe2, 0xde, 0xbb, 0x57, 0x16, 0xf5, 0xb0, 0x07, 0x12, 0xa5, 0x05, 0x03, 0x6b, 0x2e, 0xe4, 0x4d, 0x93, 0xf2, 0xff, 0x41},
	// sprites/ui.png
	{0x6e, 0xe9, 0x23, 0xdb, 0x16, 0xde, 0x8c, 0x0b, 0x18, 0xa2, 0xab, 0x34, 0xe8, 0x09, 0x8e, 0xa8, 0x1e, 0x24, 0x66, 0xef, 0xfc, 0xd9, 0x4c, 0xc8, 0xde, 0x97, 0x13, 0x27, 0x24, 0x43, 0xd0, 0xeb},
	// tiles/tileset.png
	{0xc6, 0x32, 0x9d, 0xfc, 0xac, 0xe7, 0x7a, 0x39, 0xef, 0xf9, 0x47, 0x02, 0x84, 0x6d, 0x79, 0x90, 0x7b, 0x01, 0x62, 0x3f, 0x1b, 0xf5, 0x66, 0xe1, 0xb9, 0x3e, 0x71, 0xef, 0x5a, 0x10, 0xc4, 0x28},
}

func isPlaceholderDigest(sum [32]byte) bool {
	for i := range placeholderPNGDigests {
		if placeholderPNGDigests[i] == sum {
			return true
		}
	}
	return false
}

// isPlaceholderImage reports whether the image at absPath is a known template placeholder:
// named as a placeholder, identical to an embedded placeholder pack PNG, or carrying a PNG tEXt placeholder marker.
func isPlaceholderImage(absPath string) bool {
	base := strings.ToLower(filepath.Base(absPath))
	if strings.Contains(base, "placeholder") || strings.Contains(base, "template-cover") || strings.Contains(base, "template_cover") {
		return true
	}
	data, err := os.ReadFile(absPath)
	if err != nil || len(data) == 0 {
		return false
	}
	if isPlaceholderDigest(sha256.Sum256(data)) {
		return true
	}
	return hasPNGPlaceholderTextChunk(data)
}

var pngSig = []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}

// hasPNGPlaceholderTextChunk scans PNG tEXt chunks for a "placeholder" or "nsgo-placeholder" keyword.
func hasPNGPlaceholderTextChunk(data []byte) bool {
	if len(data) < len(pngSig) || !bytes.Equal(data[:len(pngSig)], pngSig) {
		return false
	}
	if _, err := png.DecodeConfig(bytes.NewReader(data)); err != nil {
		return false
	}
	off := len(pngSig)
	for off+12 <= len(data) {
		length := int(binary.BigEndian.Uint32(data[off : off+4]))
		chunkType := string(data[off+4 : off+8])
		off += 8
		if length < 0 || off+length+4 > len(data) {
			break
		}
		if chunkType == "tEXt" {
			payload := data[off : off+length]
			if nul := bytes.IndexByte(payload, 0); nul > 0 {
				key := strings.ToLower(string(payload[:nul]))
				val := strings.ToLower(strings.TrimSpace(string(payload[nul+1:])))
				if (key == "placeholder" || key == "nsgo-placeholder") && val != "false" && val != "0" {
					return true
				}
			}
		}
		off += length + 4 // data + CRC
	}
	return false
}
