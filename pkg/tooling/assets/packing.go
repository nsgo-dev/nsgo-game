// Package assets is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package assets lays out a game's measured asset groups into the main package, named subpackages and remote files as a project's asset delivery settings place them, writes per-preset package layouts and platform subpackage declarations, and checks the result against the delivery's byte caps, for deterministic export-time package reports.
package assets

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/project"
)

// DefaultLargestFilesLimit is the default number of largest files listed per
// package in formatted reports and cap-exceeded errors.
const DefaultLargestFilesLimit = 5

// File is one shipped asset with its byte size.
type File struct {
	Path  string
	Bytes int64
}

// Group is the measured output of one named asset group.
type Group struct {
	Name  string
	Files []File
}

// Package is one package in a deterministic delivery report.
type Package struct {
	Name  string
	Files []File
	Bytes int64
}

// LargestFiles returns up to limit files in p sorted descending by byte size,
// tie-breaking ascending by path so output is deterministic. When limit <= 0,
// all files are returned. p.Files is not modified.
func (p Package) LargestFiles(limit int) []File {
	if len(p.Files) == 0 {
		return nil
	}
	out := append([]File(nil), p.Files...)
	sort.Slice(out, func(i, j int) bool {
		if out[i].Bytes != out[j].Bytes {
			return out[i].Bytes > out[j].Bytes
		}
		return out[i].Path < out[j].Path
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

// Report is the package layout and cap evaluation for one export preset.
type Report struct {
	Platform    string
	Collapsed   bool
	Main        Package
	Subpackages []Package
	Remote      []File
	RemoteBytes int64
	TotalBytes  int64
	Violations  []string
}

// Format renders a deterministic human-readable package layout and size report,
// including up to maxFiles largest files per package (defaulting to
// DefaultLargestFilesLimit when maxFiles <= 0).
func (r Report) Format(maxFiles int) string {
	if maxFiles <= 0 {
		maxFiles = DefaultLargestFilesLimit
	}
	var b strings.Builder
	if r.Platform != "" {
		if r.Collapsed {
			fmt.Fprintf(&b, "Asset delivery report (platform: %s, subpackages collapsed to main)\n", r.Platform)
		} else {
			fmt.Fprintf(&b, "Asset delivery report (platform: %s)\n", r.Platform)
		}
	} else {
		b.WriteString("Asset delivery report\n")
	}
	writePackage := func(pkg Package) {
		fmt.Fprintf(&b, "  package %s: %s (%d files)\n", pkg.Name, formatBytes(pkg.Bytes), len(pkg.Files))
		for _, f := range pkg.LargestFiles(maxFiles) {
			fmt.Fprintf(&b, "    - %s (%s)\n", f.Path, formatBytes(f.Bytes))
		}
	}
	writePackage(r.Main)
	for _, sub := range r.Subpackages {
		writePackage(sub)
	}
	if len(r.Remote) > 0 {
		fmt.Fprintf(&b, "  remote: %s (%d files)\n", formatBytes(r.RemoteBytes), len(r.Remote))
	}
	fmt.Fprintf(&b, "  total packaged: %s\n", formatBytes(r.TotalBytes))
	for _, v := range r.Violations {
		fmt.Fprintf(&b, "  violation: %s\n", v)
	}
	return b.String()
}

// CapExceededError reports package limits with a deterministic report attached.
type CapExceededError struct{ Report Report }

// Error lists the report's violations and the largest files per package.
func (e *CapExceededError) Error() string {
	var b strings.Builder
	fmt.Fprintf(&b, "assets: package caps exceeded: %s", strings.Join(e.Report.Violations, "; "))
	writeLargest := func(pkg Package) {
		largest := pkg.LargestFiles(DefaultLargestFilesLimit)
		if len(largest) == 0 {
			return
		}
		fmt.Fprintf(&b, "\n  largest files in %s (%s):", pkg.Name, formatBytes(pkg.Bytes))
		for _, f := range largest {
			fmt.Fprintf(&b, "\n    - %s (%s)", f.Path, formatBytes(f.Bytes))
		}
	}
	writeLargest(e.Report.Main)
	for _, sub := range e.Report.Subpackages {
		writeLargest(sub)
	}
	return b.String()
}

// SupportsSubpackages reports whether platformOrTarget supports platform
// subpackages (the miniprogram and minigame platforms and their targets). On
// targets where it returns false, subpackage mappings collapse into the main
// package.
func SupportsSubpackages(platformOrTarget string) bool {
	p := strings.TrimSpace(platformOrTarget)
	return p == "miniprogram" || strings.HasPrefix(p, "miniprogram_") || NSGoLaysOutSubpackages(p)
}

// NSGoLaysOutSubpackages reports whether nsgo build itself lays out a delivery's subpackages for platformOrTarget, from nsgo.yaml's minigame.subpackages (the minigame platform and its targets), before it checks the package sizes. For these the subpackages are written into nsgo.yaml before the build (MiniGameSubpackages) and ApplyLayout leaves them where NSGo put them; for the mini program targets NSGo has no such key, so ApplyLayout moves the files after the build.
func NSGoLaysOutSubpackages(platformOrTarget string) bool {
	p := strings.TrimSpace(platformOrTarget)
	return p == "minigame" || strings.HasPrefix(p, "minigame_")
}

// maxMiniGameSubpackageName is the longest subpackage name nsgo.yaml's minigame.subpackages takes.
const maxMiniGameSubpackageName = 64

// MiniGameSubpackages returns the nsgo.yaml minigame.subpackages entries that make nsgo build lay out planned's subpackages: one per subpackage that holds files, named as the delivery names it, holding the asset groups (folders under resources/) its files belong to, in name order. NSGo loads each one the first time something reads one of its files. It refuses a name NSGo would refuse: letters, digits, _ and -, starting with a letter or digit, at most 64 characters, not nsgo-app, unique without regard to case.
func MiniGameSubpackages(planned Report) ([]project.NSGoMiniGameSubpackage, error) {
	var out []project.NSGoMiniGameSubpackage
	seen := map[string]string{}
	for _, sub := range planned.Subpackages {
		if len(sub.Files) == 0 {
			continue
		}
		if err := checkMiniGameSubpackageName(sub.Name); err != nil {
			return nil, err
		}
		folded := strings.ToLower(sub.Name)
		if prior, dup := seen[folded]; dup {
			return nil, fmt.Errorf("assets: mini game subpackages %q and %q differ only in case", prior, sub.Name)
		}
		seen[folded] = sub.Name
		var groups []string
		for _, f := range sub.Files {
			group, _, _ := strings.Cut(f.Path, "/")
			if !slices.Contains(groups, group) {
				groups = append(groups, group)
			}
		}
		sort.Strings(groups)
		out = append(out, project.NSGoMiniGameSubpackage{Name: sub.Name, Resources: groups})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func checkMiniGameSubpackageName(name string) error {
	ok := name != "" && len(name) <= maxMiniGameSubpackageName && !strings.EqualFold(name, "nsgo-app")
	for i := 0; ok && i < len(name); i++ {
		c := name[i]
		alnum := c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
		ok = alnum || i > 0 && (c == '_' || c == '-')
	}
	if !ok {
		return fmt.Errorf("assets: mini game subpackage name %q must be letters, digits, _ and -, start with a letter or digit, be at most %d characters and not be nsgo-app", name, maxMiniGameSubpackageName)
	}
	return nil
}

// LayoutOptions configures LayoutWithOptions.
type LayoutOptions struct {
	// Platform is the export platform or target name (such as "miniprogram",
	// "miniprogram_wechat", "web", or "macos"). When non-empty and
	// !SupportsSubpackages(Platform), subpackage groups collapse into Main.
	// When empty, subpackages are kept separate.
	Platform string
	// Delivery is the preset's asset delivery mapping and caps.
	Delivery *project.AssetDelivery
	// Groups are the measured named asset groups.
	Groups []Group
	// MainExtras are extra files always shipped in the main package (such as
	// loose top-level resources or built runtime/code files) whose sizes count
	// toward main and total caps.
	MainExtras []File
	// ExtraPackages are extra packages produced by the platform build tool
	// (such as NSGo's nsgo-app module subpackage) whose sizes count toward the
	// total package cap.
	ExtraPackages []Package
}

// Layout places each measured group according to delivery. Unmentioned groups
// stay in main. The files of each package and the remote files are sorted by
// path, and subpackages by name, so reports are stable across filesystem
// traversal order; the groups passed in are not modified. A subpackage may not
// be named main.
//
// TotalBytes is the sum of all packaged files (Main plus Subpackages); remote
// files are served from a remote origin instead of a package and are summed in
// RemoteBytes.
func Layout(delivery *project.AssetDelivery, groups []Group) (Report, error) {
	return LayoutWithOptions(LayoutOptions{
		Delivery: delivery,
		Groups:   groups,
	})
}

// LayoutForPlatform lays out groups for platform according to delivery. On
// targets that do not support subpackages (such as web and native desktop or
// mobile platforms), subpackage groups collapse into the main package while
// still validating delivery names and checking caps.
func LayoutForPlatform(platform string, delivery *project.AssetDelivery, groups []Group) (Report, error) {
	return LayoutWithOptions(LayoutOptions{
		Platform: platform,
		Delivery: delivery,
		Groups:   groups,
	})
}

// LayoutWithOptions lays out groups with optional platform collapsing and extra
// main/subpackage files.
func LayoutWithOptions(opts LayoutOptions) (Report, error) {
	var out Report
	out.Platform = opts.Platform
	collapse := opts.Platform != "" && !SupportsSubpackages(opts.Platform)
	out.Collapsed = collapse

	delivery := opts.Delivery
	placements := map[string]string{}
	if delivery != nil {
		claim := func(g, where string) error {
			if strings.TrimSpace(g) == "" {
				return fmt.Errorf("assets: empty delivery group in %s", where)
			}
			if prior, ok := placements[g]; ok {
				return fmt.Errorf("assets: group %q appears in both %s and %s", g, prior, where)
			}
			placements[g] = where
			return nil
		}
		for _, g := range delivery.Main {
			if err := claim(g, "main"); err != nil {
				return out, err
			}
		}
		subpackageNames := make([]string, 0, len(delivery.Subpackages))
		for name := range delivery.Subpackages {
			subpackageNames = append(subpackageNames, name)
		}
		sort.Strings(subpackageNames)
		for _, name := range subpackageNames {
			if name == "" || name == "main" {
				return out, fmt.Errorf("assets: subpackage name %q is reserved or empty", name)
			}
			if name == "." || name == ".." || strings.ContainsAny(name, `/\`) {
				return out, fmt.Errorf("assets: subpackage name %q must be a single path segment", name)
			}
			gs := delivery.Subpackages[name]
			for _, g := range gs {
				if err := claim(g, "subpackage:"+name); err != nil {
					return out, err
				}
			}
		}
		for _, g := range delivery.Remote {
			if err := claim(g, "remote"); err != nil {
				return out, err
			}
		}
	}

	byName := map[string]Group{}
	for _, g := range opts.Groups {
		if g.Name == "" {
			return out, fmt.Errorf("assets: empty group name")
		}
		if _, ok := byName[g.Name]; ok {
			return out, fmt.Errorf("assets: duplicate group %q", g.Name)
		}
		// Copy the files so sorting them below leaves the caller's slices as they were.
		g.Files = append([]File(nil), g.Files...)
		byName[g.Name] = g
	}

	placementNames := make([]string, 0, len(placements))
	for name := range placements {
		placementNames = append(placementNames, name)
	}
	sort.Strings(placementNames)
	for _, name := range placementNames {
		if _, ok := byName[name]; !ok {
			return out, fmt.Errorf("assets: delivery references unknown group %q", name)
		}
	}

	names := make([]string, 0, len(byName))
	for name := range byName {
		names = append(names, name)
	}
	sort.Strings(names)

	packages := map[string]*Package{}
	ensurePkg := func(pkgName string) *Package {
		p := packages[pkgName]
		if p == nil {
			p = &Package{Name: pkgName}
			packages[pkgName] = p
		}
		return p
	}
	if len(opts.MainExtras) > 0 {
		p := ensurePkg("main")
		p.Files = append(p.Files, opts.MainExtras...)
	}
	for _, ep := range opts.ExtraPackages {
		if ep.Name == "" {
			continue
		}
		p := ensurePkg(ep.Name)
		p.Files = append(p.Files, ep.Files...)
	}

	for _, name := range names {
		g := byName[name]
		where := placements[name]
		if where == "" {
			where = "main"
		}
		if where == "remote" {
			out.Remote = append(out.Remote, g.Files...)
			continue
		}
		pkgName := "main"
		if strings.HasPrefix(where, "subpackage:") && !collapse {
			pkgName = strings.TrimPrefix(where, "subpackage:")
		}
		p := ensurePkg(pkgName)
		p.Files = append(p.Files, g.Files...)
	}

	for _, p := range packages {
		sortFiles(p.Files)
		for _, f := range p.Files {
			p.Bytes += max(f.Bytes, 0)
		}
	}
	if mainPackage := packages["main"]; mainPackage != nil {
		out.Main = *mainPackage
	} else {
		out.Main.Name = "main"
	}
	for _, name := range sortedPackageNames(packages) {
		if name == "main" {
			continue
		}
		out.Subpackages = append(out.Subpackages, *packages[name])
	}
	sortFiles(out.Remote)
	for _, f := range out.Remote {
		out.RemoteBytes += max(f.Bytes, 0)
	}
	out.TotalBytes = out.Main.Bytes
	for _, p := range out.Subpackages {
		out.TotalBytes += p.Bytes
	}

	return evaluateCaps(out, delivery)
}

func evaluateCaps(out Report, delivery *project.AssetDelivery) (Report, error) {
	out.Violations = nil
	if delivery != nil && delivery.Caps != nil {
		if delivery.Caps.Main > 0 && out.Main.Bytes > delivery.Caps.Main {
			out.Violations = append(out.Violations, fmt.Sprintf("main is %d bytes over %d (%s / %s)",
				out.Main.Bytes-delivery.Caps.Main, delivery.Caps.Main,
				formatBytes(out.Main.Bytes), formatBytes(delivery.Caps.Main)))
		}
		if delivery.Caps.Total > 0 && out.TotalBytes > delivery.Caps.Total {
			out.Violations = append(out.Violations, fmt.Sprintf("total is %d bytes over %d (%s / %s)",
				out.TotalBytes-delivery.Caps.Total, delivery.Caps.Total,
				formatBytes(out.TotalBytes), formatBytes(delivery.Caps.Total)))
		}
	}
	if len(out.Violations) > 0 {
		return out, &CapExceededError{Report: out}
	}
	return out, nil
}

// sortFiles orders files by path, and files with the same path, which two groups may both list, by size, so the order never depends on the order of the groups or of their files.
func sortFiles(files []File) {
	sort.Slice(files, func(i, j int) bool {
		if files[i].Path != files[j].Path {
			return files[i].Path < files[j].Path
		}
		return files[i].Bytes < files[j].Bytes
	})
}

func sortedPackageNames(m map[string]*Package) []string {
	out := make([]string, 0, len(m))
	for n := range m {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

func formatBytes(n int64) string {
	const mib = 1024 * 1024
	const kib = 1024
	switch {
	case n >= mib:
		return fmt.Sprintf("%.2f MiB (%d B)", float64(n)/mib, n)
	case n >= kib:
		return fmt.Sprintf("%.2f KiB (%d B)", float64(n)/kib, n)
	default:
		return fmt.Sprintf("%d B", n)
	}
}
