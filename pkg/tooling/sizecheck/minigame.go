package sizecheck

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
)

// MiniGameMainPackageLimit is the 4 MiB main-package limit enforced by WeChat and Douyin mini games.
const MiniGameMainPackageLimit int64 = 4 * bytesPerMiB

// MiniGameBudget defines size caps (in bytes) for mini-game packages (WeChat / Douyin).
// Any limit <= 0 is treated as unbounded.
type MiniGameBudget struct {
	// Platform names the mini-game platform (for example "wechat" or "douyin").
	Platform string `json:"platform,omitempty"`
	// MaxMainBytes caps the main package size (4 MiB on WeChat and Douyin).
	MaxMainBytes int64 `json:"max_main_bytes"`
	// MaxSubpackageBytes caps any single subpackage (20 MiB on Douyin; 0 for unbounded on WeChat).
	MaxSubpackageBytes int64 `json:"max_subpackage_bytes,omitempty"`
	// MaxTotalBytes caps the sum of main package and all subpackages (30 MiB on WeChat, 20 MiB on Douyin).
	MaxTotalBytes int64 `json:"max_total_bytes,omitempty"`
	// Note documents the rationale behind the budget thresholds.
	Note string `json:"note,omitempty"`
}

// DefaultWeChatMiniGameBudget returns WeChat mini game's documented package limits
// (4 MiB main package, 30 MiB total across all packages).
func DefaultWeChatMiniGameBudget() MiniGameBudget {
	return MiniGameBudget{
		Platform:      "wechat",
		MaxMainBytes:  MiniGameMainPackageLimit,
		MaxTotalBytes: 30 * bytesPerMiB,
		Note:          "WeChat mini-game limits: 4 MiB main package, 30 MiB total.",
	}
}

// DefaultDouyinMiniGameBudget returns Douyin mini game's documented package limits
// (4 MiB main package, 20 MiB per subpackage, 20 MiB total).
func DefaultDouyinMiniGameBudget() MiniGameBudget {
	return MiniGameBudget{
		Platform:           "douyin",
		MaxMainBytes:       MiniGameMainPackageLimit,
		MaxSubpackageBytes: 20 * bytesPerMiB,
		MaxTotalBytes:      20 * bytesPerMiB,
		Note:               "Douyin mini-game limits: 4 MiB main package, 20 MiB per subpackage, 20 MiB total.",
	}
}

// LoadMiniGameBudget reads and decodes a MiniGameBudget JSON file from filePath.
func LoadMiniGameBudget(filePath string) (MiniGameBudget, error) {
	data, err := os.ReadFile(filePath)
	if err != nil {
		return MiniGameBudget{}, loaderr.Locate(err, filePath, nil, "check the mini-game budget file path")
	}
	var b MiniGameBudget
	if err := json.Unmarshal(data, &b); err != nil {
		return MiniGameBudget{}, loaderr.Locate(err, filePath, data, "correct the mini-game budget JSON file")
	}
	return b, nil
}

// MiniGameSubpackageSize records the measured size and file count of one mini-game subpackage.
type MiniGameSubpackageSize struct {
	Name      string `json:"name"`
	Root      string `json:"root"`
	Bytes     int64  `json:"bytes"`
	FileCount int    `json:"file_count"`
}

// MiniGameReport holds the measured main-package, subpackage, and total sizes for a mini-game directory.
type MiniGameReport struct {
	Path             string                   `json:"path"`
	Kind             PackageKind              `json:"kind"`
	MainBytes        int64                    `json:"main_bytes"`
	MainFileCount    int                      `json:"main_file_count"`
	Subpackages      []MiniGameSubpackageSize `json:"subpackages,omitempty"`
	TotalBytes       int64                    `json:"total_bytes"`
	TotalFileCount   int                      `json:"total_file_count"`
	LargestMainFiles []FileEntry              `json:"largest_main_files,omitempty"`
	Budget           MiniGameBudget           `json:"budget"`
	Violations       []string                 `json:"violations,omitempty"`
	Passed           bool                     `json:"passed"`
}

type miniGameManifest struct {
	Subpackages      []miniGameSubpackageDecl `json:"subpackages"`
	SubPackagesCamel []miniGameSubpackageDecl `json:"subPackages"`
}

type miniGameSubpackageDecl struct {
	Name string `json:"name"`
	Root string `json:"root"`
}

// InspectMiniGameDir walks a built mini-game directory, reading game.json's subpackages / subPackages
// declarations when present, and measures main-package bytes, per-subpackage bytes, and largest main files.
func InspectMiniGameDir(dir string) (MiniGameReport, error) {
	st, err := os.Stat(dir)
	if err != nil {
		return MiniGameReport{}, err
	}
	if !st.IsDir() {
		return MiniGameReport{}, fmt.Errorf("sizecheck: mini-game path %q is not a directory", dir)
	}

	subRoots, err := discoverMiniGameSubpackages(dir)
	if err != nil {
		return MiniGameReport{}, err
	}
	// Sort longest root prefix first so nested roots match the most specific subpackage.
	slices.SortFunc(subRoots, func(a, b miniGameSubpackageDecl) int {
		if len(a.Root) != len(b.Root) {
			if len(a.Root) > len(b.Root) {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Root, b.Root)
	})

	subAgg := make(map[string]*MiniGameSubpackageSize, len(subRoots))
	for _, s := range subRoots {
		subAgg[s.Root] = &MiniGameSubpackageSize{Name: s.Name, Root: s.Root}
	}

	rep := MiniGameReport{
		Path:   dir,
		Kind:   PackageKindMiniGame,
		Passed: true,
	}
	var mainFiles []FileEntry

	err = filepath.WalkDir(dir, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil || !info.Mode().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		sz := info.Size()
		rep.TotalBytes += sz
		rep.TotalFileCount++

		matched := false
		for _, s := range subRoots {
			if strings.HasPrefix(rel, s.Root) {
				agg := subAgg[s.Root]
				agg.Bytes += sz
				agg.FileCount++
				matched = true
				break
			}
		}
		if !matched {
			rep.MainBytes += sz
			rep.MainFileCount++
			mainFiles = append(mainFiles, FileEntry{
				Path:              rel,
				Category:          "main",
				CompressedBytes:   sz,
				UncompressedBytes: sz,
			})
		}
		return nil
	})
	if err != nil {
		return MiniGameReport{}, err
	}

	subList := make([]MiniGameSubpackageSize, 0, len(subAgg))
	for _, s := range subAgg {
		subList = append(subList, *s)
	}
	slices.SortFunc(subList, func(a, b MiniGameSubpackageSize) int {
		if a.Name != b.Name {
			return strings.Compare(a.Name, b.Name)
		}
		return strings.Compare(a.Root, b.Root)
	})
	rep.Subpackages = subList

	slices.SortFunc(mainFiles, func(a, b FileEntry) int {
		if a.CompressedBytes != b.CompressedBytes {
			if a.CompressedBytes > b.CompressedBytes {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Path, b.Path)
	})
	if len(mainFiles) > DefaultTopLargestFiles {
		mainFiles = mainFiles[:DefaultTopLargestFiles]
	}
	rep.LargestMainFiles = mainFiles
	return rep, nil
}

func discoverMiniGameSubpackages(dir string) ([]miniGameSubpackageDecl, error) {
	seen := make(map[string]miniGameSubpackageDecl)
	add := func(name, root string) {
		r := strings.ReplaceAll(strings.TrimSpace(root), "\\", "/")
		r = strings.TrimLeft(r, "/")
		if r == "" {
			return
		}
		r = path.Clean(r)
		if r == "" || r == "." || r == ".." || strings.HasPrefix(r, "../") {
			return
		}
		r += "/"
		name = strings.TrimSpace(name)
		if name == "" {
			name = strings.TrimSuffix(r, "/")
		}
		if _, ok := seen[r]; !ok {
			seen[r] = miniGameSubpackageDecl{Name: name, Root: r}
		}
	}

	manifestPath := filepath.Join(dir, "game.json")
	data, err := os.ReadFile(manifestPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, loaderr.Locate(err, manifestPath, nil, "check permissions on game.json")
	}
	var m miniGameManifest
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, loaderr.Locate(err, manifestPath, data, "correct the JSON syntax in game.json")
	}
	for _, s := range m.Subpackages {
		add(s.Name, s.Root)
	}
	for _, s := range m.SubPackagesCamel {
		add(s.Name, s.Root)
	}

	out := make([]miniGameSubpackageDecl, 0, len(seen))
	for _, s := range seen {
		out = append(out, s)
	}
	return out, nil
}

// EvaluateMiniGameBudget checks rep against budget's main-package, per-subpackage, and total caps.
func EvaluateMiniGameBudget(rep MiniGameReport, budget MiniGameBudget) MiniGameReport {
	rep.Budget = budget
	rep.Violations = nil

	if budget.MaxMainBytes > 0 && rep.MainBytes > budget.MaxMainBytes {
		rep.Violations = append(rep.Violations, fmt.Sprintf("mini-game main package %s exceeds budget %s (+%s)",
			formatBytes(rep.MainBytes), formatBytes(budget.MaxMainBytes), formatBytes(rep.MainBytes-budget.MaxMainBytes)))
	}
	if budget.MaxSubpackageBytes > 0 {
		for _, sub := range rep.Subpackages {
			if sub.Bytes > budget.MaxSubpackageBytes {
				rep.Violations = append(rep.Violations, fmt.Sprintf("mini-game subpackage %q (%s) %s exceeds budget %s (+%s)",
					sub.Name, sub.Root, formatBytes(sub.Bytes), formatBytes(budget.MaxSubpackageBytes), formatBytes(sub.Bytes-budget.MaxSubpackageBytes)))
			}
		}
	}
	if budget.MaxTotalBytes > 0 && rep.TotalBytes > budget.MaxTotalBytes {
		rep.Violations = append(rep.Violations, fmt.Sprintf("mini-game total size %s exceeds budget %s (+%s)",
			formatBytes(rep.TotalBytes), formatBytes(budget.MaxTotalBytes), formatBytes(rep.TotalBytes-budget.MaxTotalBytes)))
	}
	rep.Passed = len(rep.Violations) == 0
	return rep
}

// MiniGameBudgetExceededError is returned by CheckMiniGameDir when one or more
// limits in MiniGameBudget are exceeded.
type MiniGameBudgetExceededError struct {
	Report MiniGameReport
}

// Error reports how many limits were exceeded followed by every violation.
func (e *MiniGameBudgetExceededError) Error() string {
	return fmt.Sprintf("minigame size budget exceeded (%d violation(s)): %s",
		len(e.Report.Violations), strings.Join(e.Report.Violations, "; "))
}

// CheckMiniGameDir inspects dir and evaluates it against budget.
// When one or more limits are exceeded, it returns both the report and a *MiniGameBudgetExceededError.
func CheckMiniGameDir(dir string, budget MiniGameBudget) (MiniGameReport, error) {
	rep, err := InspectMiniGameDir(dir)
	if err != nil {
		return MiniGameReport{}, err
	}
	rep = EvaluateMiniGameBudget(rep, budget)
	if !rep.Passed {
		return rep, &MiniGameBudgetExceededError{Report: rep}
	}
	return rep, nil
}

// FormatMiniGameReport renders a Markdown summary for a MiniGameReport.
func FormatMiniGameReport(rep MiniGameReport) string {
	var b strings.Builder
	status := "PASS"
	if !rep.Passed {
		status = "FAIL"
	}
	title := "Mini-Game Size Budget"
	if rep.Budget.Platform != "" {
		title = fmt.Sprintf("Mini-Game (%s) Size Budget", rep.Budget.Platform)
	}
	fmt.Fprintf(&b, "## %s — %s\n\n", title, status)
	if rep.Path != "" {
		fmt.Fprintf(&b, "- **Package**: `%s`\n", rep.Path)
	}
	if rep.Budget.Note != "" {
		fmt.Fprintf(&b, "- **Budget note**: %s\n", rep.Budget.Note)
	}
	b.WriteString("\n")
	b.WriteString("| Package | Files | Size | Budget | Usage |\n")
	b.WriteString("| --- | ---: | ---: | ---: | ---: |\n")
	writeBudgetRow(&b, "Main package", rep.MainFileCount, rep.MainBytes, rep.Budget.MaxMainBytes)
	for _, sub := range rep.Subpackages {
		writeBudgetRow(&b, fmt.Sprintf("Subpackage `%s` (`%s`)", sub.Name, sub.Root), sub.FileCount, sub.Bytes, rep.Budget.MaxSubpackageBytes)
	}
	writeBudgetRow(&b, "Total", rep.TotalFileCount, rep.TotalBytes, rep.Budget.MaxTotalBytes)
	b.WriteString("\n")

	if len(rep.Violations) > 0 {
		b.WriteString("### Budget Violations\n\n")
		for _, v := range rep.Violations {
			fmt.Fprintf(&b, "- %s\n", v)
		}
		b.WriteString("\n")
	}

	if len(rep.LargestMainFiles) > 0 {
		fmt.Fprintf(&b, "### Largest Main-Package Files (Top %d)\n\n", len(rep.LargestMainFiles))
		b.WriteString("| # | Path | Size |\n")
		b.WriteString("| ---: | --- | ---: |\n")
		for i, f := range rep.LargestMainFiles {
			fmt.Fprintf(&b, "| %d | `%s` | %s |\n", i+1, f.Path, formatBytes(f.CompressedBytes))
		}
		b.WriteString("\n")
	}
	return b.String()
}

func writeBudgetRow(b *strings.Builder, label string, files int, size, limit int64) {
	budgetCell := "-"
	usageCell := "-"
	if limit > 0 {
		budgetCell = formatBytes(limit)
		usageCell = fmt.Sprintf("%.1f%%", pctOf(size, limit))
		if size > limit {
			usageCell += " (OVER)"
		}
	}
	fmt.Fprintf(b, "| %s | %d | %s | %s | %s |\n", label, files, formatBytes(size), budgetCell, usageCell)
}
