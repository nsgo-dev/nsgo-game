package project

import (
	"bytes"
	"fmt"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// NSGoFileName is NSGo's own project file, beside game.yaml.
const NSGoFileName = "nsgo.yaml"

// Platforms are the export preset platforms, each a name nsgo build -target accepts.
var Platforms = []string{"macos", "windows", "linux", "ios", "tvos", "watchos", "android", "harmonyos", "web", "miniprogram", "minigame"}

// nsgoTargets mirror the targets NSGo v0.2.0's nsgo build accepts (the unexported targets list in cmd/nsgo/build.go), since NSGo exports no list of its own; update it when NSGo adds a target (nsgo-dev/nsgo#2259).
var nsgoTargets = []string{
	"macos_arm64", "macos_x64",
	"windows_arm64", "windows_x64",
	"linux_arm64", "linux_x64",
	"ios", "ios_simulator",
	"tvos", "tvos_simulator",
	"watchos", "watchos_simulator",
	"android_arm64", "android_x64",
	"harmonyos",
	"web",
	"miniprogram_wechat", "miniprogram_qq", "miniprogram_alipay", "miniprogram_douyin",
	"minigame_wechat", "minigame_douyin",
}

// platformOf is the platform an NSGo target belongs to.
func platformOf(target string) string {
	platform, _, _ := strings.Cut(target, "_")
	return platform
}

// TargetsOf returns the NSGo build targets a preset for platform may list.
func TargetsOf(platform string) []string {
	var out []string
	for _, t := range nsgoTargets {
		if platformOf(t) == platform {
			out = append(out, t)
		}
	}
	return out
}

// IsPortableTarget reports whether target (or platform name) builds on every host (macOS, Linux, and Windows) with plain Go, without macOS, Xcode, or an Android NDK.
func IsPortableTarget(target string) bool {
	switch platformOf(target) {
	case "macos", "ios", "tvos", "watchos":
		return false
	}
	return target != "android_x64"
}

// BuildTargets returns the unique NSGo build targets of every export preset in first-seen order: each preset's Targets, or its platform name when it lists none. It returns nil without export presets.
func (f *File) BuildTargets() []string {
	if f.Export == nil {
		return nil
	}
	var out []string
	add := func(t string) {
		if !slices.Contains(out, t) {
			out = append(out, t)
		}
	}
	for _, p := range f.Export.Presets {
		if len(p.Targets) == 0 {
			add(p.Platform)
			continue
		}
		for _, t := range p.Targets {
			add(t)
		}
	}
	return out
}

// PortableBuildTargets returns the subset of BuildTargets that every host can build with plain `nsgo build` (omitting Apple targets and android_x64). It returns nil when BuildTargets has no portable targets.
func (f *File) PortableBuildTargets() []string {
	var out []string
	for _, t := range f.BuildTargets() {
		if IsPortableTarget(t) {
			out = append(out, t)
		}
	}
	return out
}

// nsgoBuildTargets returns the build.targets SyncNSGo writes into nsgo.yaml: PortableBuildTargets when at least one preset target is portable, else BuildTargets (for Apple-only projects).
func (f *File) nsgoBuildTargets() []string {
	if portable := f.PortableBuildTargets(); len(portable) > 0 {
		return portable
	}
	return f.BuildTargets()
}

// Preset returns the export preset for platform.
func (f *File) Preset(platform string) (Preset, bool) {
	if f.Export != nil {
		for _, p := range f.Export.Presets {
			if p.Platform == platform {
				return p, true
			}
		}
	}
	return Preset{}, false
}

// nsgoOwned is the part of nsgo.yaml that game.yaml owns.
type nsgoOwned struct {
	Name       string `yaml:"name"`
	ID         string `yaml:"id"`
	Version    string `yaml:"version"`
	Appearance string `yaml:"appearance"`
	Build      struct {
		Output  string   `yaml:"output"`
		Targets []string `yaml:"targets"`
	} `yaml:"build"`
}

func (f *File) owned() nsgoOwned {
	var o nsgoOwned
	o.Name, o.ID, o.Version, o.Appearance = f.Name, f.ID, f.AppVersion, f.Window.Appearance
	if f.Export != nil {
		o.Build.Output = f.Export.Output
		o.Build.Targets = f.nsgoBuildTargets()
	}
	return o
}

// CheckNSGo reports the fields of nsgoYAML, an nsgo.yaml's contents, that disagree with f: name, id, version, appearance, build.output and build.targets, which game.yaml owns. For build.targets, both the portable cross-host targets (written by SyncNSGo) and the full BuildTargets list are accepted. It returns nil when they all agree.
func (f *File) CheckNSGo(nsgoYAML []byte) error {
	if err := Validate(f); err != nil {
		return err
	}
	var got nsgoOwned
	if err := yaml.Unmarshal(nsgoYAML, &got); err != nil {
		return fmt.Errorf("project: %s: %w", NSGoFileName, err)
	}
	want := f.owned()
	var diffs []string
	diff := func(key, got, want string) {
		if got != want {
			diffs = append(diffs, fmt.Sprintf("%s is %q, game.yaml has %q", key, got, want))
		}
	}
	diff("name", got.Name, want.Name)
	diff("id", got.ID, want.ID)
	diff("version", got.Version, want.Version)
	diff("appearance", got.Appearance, want.Appearance)
	diff("build.output", got.Build.Output, want.Build.Output)
	allTargets := f.BuildTargets()
	if !slices.Equal(got.Build.Targets, want.Build.Targets) && !slices.Equal(got.Build.Targets, allTargets) {
		diffs = append(diffs, fmt.Sprintf("build.targets is %v, game.yaml has %v", got.Build.Targets, want.Build.Targets))
	}
	if len(diffs) > 0 {
		return fmt.Errorf("project: %s disagrees with %s: %s", NSGoFileName, FileName, strings.Join(diffs, "; "))
	}
	return nil
}

// SyncNSGo returns nsgoYAML, an nsgo.yaml's contents (empty for a new one), with the fields game.yaml owns set from f: name, id, version, appearance, build.output and build.targets (filtered to cross-host targets when any preset is portable so plain `nsgo build` succeeds on every host). Fields f leaves empty are removed; every other key and comment is kept.
func (f *File) SyncNSGo(nsgoYAML []byte) ([]byte, error) {
	if err := Validate(f); err != nil {
		return nil, err
	}
	var doc yaml.Node
	if len(bytes.TrimSpace(nsgoYAML)) > 0 {
		if err := yaml.Unmarshal(nsgoYAML, &doc); err != nil {
			return nil, fmt.Errorf("project: %s: %w", NSGoFileName, err)
		}
	}
	if doc.Kind == 0 {
		doc = yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{{Kind: yaml.MappingNode, Tag: "!!map"}}}
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, fmt.Errorf("project: %s is not a YAML mapping", NSGoFileName)
	}
	root := doc.Content[0]
	o := f.owned()
	setScalar(root, "name", o.Name)
	setScalar(root, "id", o.ID)
	setScalar(root, "version", o.Version)
	setScalar(root, "appearance", o.Appearance)

	build := mappingValue(root, "build")
	if isNull(build) {
		// NSGo reads an empty build key as no build settings: treat it as missing.
		deleteKey(root, "build")
		build = nil
	}
	if build == nil && (o.Build.Output != "" || len(o.Build.Targets) > 0) {
		build = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		root.Content = append(root.Content, scalarNode("build"), build)
	}
	if build != nil {
		if build.Kind != yaml.MappingNode {
			return nil, fmt.Errorf("project: %s build is not a mapping", NSGoFileName)
		}
		setScalar(build, "output", o.Build.Output)
		setTargets(build, o.Build.Targets)
		if len(build.Content) == 0 {
			deleteKey(root, "build")
		}
	}

	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(&doc); err != nil {
		_ = enc.Close()
		return nil, fmt.Errorf("project: encode %s: %w", NSGoFileName, err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("project: encode %s: %w", NSGoFileName, err)
	}
	return buf.Bytes(), nil
}

// SetNSGoMiniProgramAppID returns nsgoYAML, an nsgo.yaml's contents (empty for a new one), with miniprogram.appid.<platform> set to appID, or removed when appID is empty. platform is the name after miniprogram_ in an NSGo target (wechat, qq, alipay, douyin). Every other key and comment is kept. NSGo reads this AppID when it builds the mini program target.
func SetNSGoMiniProgramAppID(nsgoYAML []byte, platform, appID string) ([]byte, error) {
	if !slices.Contains(nsgoTargets, "miniprogram_"+platform) {
		return nil, fmt.Errorf("project: unknown mini program platform %q", platform)
	}
	var doc yaml.Node
	if len(bytes.TrimSpace(nsgoYAML)) > 0 {
		if err := yaml.Unmarshal(nsgoYAML, &doc); err != nil {
			return nil, fmt.Errorf("project: %s: %w", NSGoFileName, err)
		}
	}
	if doc.Kind == 0 {
		doc = yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{{Kind: yaml.MappingNode, Tag: "!!map"}}}
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, fmt.Errorf("project: %s is not a YAML mapping", NSGoFileName)
	}
	root := doc.Content[0]
	mini := mappingValue(root, "miniprogram")
	if isNull(mini) {
		deleteKey(root, "miniprogram")
		mini = nil
	}
	if mini == nil {
		if appID == "" {
			return nsgoYAML, nil
		}
		mini = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		root.Content = append(root.Content, scalarNode("miniprogram"), mini)
	}
	if mini.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("project: %s miniprogram is not a mapping", NSGoFileName)
	}
	ids := mappingValue(mini, "appid")
	if isNull(ids) {
		deleteKey(mini, "appid")
		ids = nil
	}
	if ids == nil {
		ids = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		mini.Content = append(mini.Content, scalarNode("appid"), ids)
	}
	if ids.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("project: %s miniprogram.appid is not a mapping", NSGoFileName)
	}
	setScalar(ids, platform, appID)
	if len(ids.Content) == 0 {
		deleteKey(mini, "appid")
	}
	if len(mini.Content) == 0 {
		deleteKey(root, "miniprogram")
	}

	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(&doc); err != nil {
		_ = enc.Close()
		return nil, fmt.Errorf("project: encode %s: %w", NSGoFileName, err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("project: encode %s: %w", NSGoFileName, err)
	}
	return buf.Bytes(), nil
}

// NSGoMiniGameSubpackage is one entry of nsgo.yaml's minigame.subpackages, which nsgo build lays out in a mini game's package (subpackages/<name>/resources/...), declares in game.json and maps for the runtime before it checks the package sizes.
type NSGoMiniGameSubpackage struct {
	// Name names the subpackage and its folder: letters, digits, _ and -, starting with a letter or digit, at most 64 characters, not nsgo-app.
	Name string `yaml:"name"`
	// Resources are the paths under resources/ it holds: a file, a folder and everything in it, or a path.Match pattern.
	Resources []string `yaml:"resources"`
	// Preload loads the subpackage before the game's Go code starts; otherwise NSGo loads it the first time something reads one of its files.
	Preload bool `yaml:"preload,omitempty"`
}

// SetNSGoMiniGameSubpackages returns nsgoYAML, an nsgo.yaml's contents (empty for a new one), with minigame.subpackages set to subs, or removed when subs is empty (and minigame with it when nothing else is left in it). Every other key and comment is kept.
func SetNSGoMiniGameSubpackages(nsgoYAML []byte, subs []NSGoMiniGameSubpackage) ([]byte, error) {
	return editNSGoMapping(nsgoYAML, "minigame", func(mini *yaml.Node) error {
		if len(subs) == 0 {
			deleteKey(mini, "subpackages")
			return nil
		}
		seq := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
		for _, s := range subs {
			if s.Name == "" || len(s.Resources) == 0 {
				return fmt.Errorf("project: minigame subpackage %q needs a name and at least one resource", s.Name)
			}
			entry := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
			resources := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Style: yaml.FlowStyle}
			for _, r := range s.Resources {
				resources.Content = append(resources.Content, scalarNode(r))
			}
			entry.Content = append(entry.Content, scalarNode("name"), scalarNode(s.Name), scalarNode("resources"), resources)
			if s.Preload {
				entry.Content = append(entry.Content, scalarNode("preload"), &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: "true"})
			}
			seq.Content = append(seq.Content, entry)
		}
		if i := keyIndex(mini, "subpackages"); i >= 0 {
			old := mini.Content[i+1]
			seq.HeadComment, seq.LineComment, seq.FootComment = old.HeadComment, old.LineComment, old.FootComment
			mini.Content[i+1] = seq
			return nil
		}
		mini.Content = append(mini.Content, scalarNode("subpackages"), seq)
		return nil
	})
}

// NSGoMiniGameSubpackages returns nsgo.yaml's minigame.subpackages from nsgoYAML, nil when it has none.
func NSGoMiniGameSubpackages(nsgoYAML []byte) ([]NSGoMiniGameSubpackage, error) {
	var file struct {
		MiniGame struct {
			Subpackages []NSGoMiniGameSubpackage `yaml:"subpackages"`
		} `yaml:"minigame"`
	}
	if err := yaml.Unmarshal(nsgoYAML, &file); err != nil {
		return nil, fmt.Errorf("project: %s: %w", NSGoFileName, err)
	}
	return file.MiniGame.Subpackages, nil
}

// SetNSGoMiniGameAppID returns nsgoYAML, an nsgo.yaml's contents (empty for a new one), with minigame.appid.<platform> set to appID, or removed when appID is empty. platform is the name after minigame_ in an NSGo target (wechat, douyin). A mini game's AppID differs from its developer's mini program's; NSGo builds the mini game with it, falling back to miniprogram.appid.<platform> with a warning when it is unset. Every other key and comment is kept.
func SetNSGoMiniGameAppID(nsgoYAML []byte, platform, appID string) ([]byte, error) {
	if !slices.Contains(nsgoTargets, "minigame_"+platform) {
		return nil, fmt.Errorf("project: unknown mini game platform %q", platform)
	}
	return editNSGoMapping(nsgoYAML, "minigame", func(mini *yaml.Node) error {
		ids := mappingValue(mini, "appid")
		if isNull(ids) {
			deleteKey(mini, "appid")
			ids = nil
		}
		if ids == nil {
			if appID == "" {
				return nil
			}
			ids = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
			mini.Content = append(mini.Content, scalarNode("appid"), ids)
		}
		if ids.Kind != yaml.MappingNode {
			return fmt.Errorf("project: %s minigame.appid is not a mapping", NSGoFileName)
		}
		setScalar(ids, platform, appID)
		if len(ids.Content) == 0 {
			deleteKey(mini, "appid")
		}
		return nil
	})
}

// editNSGoMapping returns nsgoYAML with edit applied to its top-level mapping key (created when missing, removed when edit leaves it empty), keeping every other key and comment.
func editNSGoMapping(nsgoYAML []byte, key string, edit func(*yaml.Node) error) ([]byte, error) {
	var doc yaml.Node
	if len(bytes.TrimSpace(nsgoYAML)) > 0 {
		if err := yaml.Unmarshal(nsgoYAML, &doc); err != nil {
			return nil, fmt.Errorf("project: %s: %w", NSGoFileName, err)
		}
	}
	if doc.Kind == 0 {
		doc = yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{{Kind: yaml.MappingNode, Tag: "!!map"}}}
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, fmt.Errorf("project: %s is not a YAML mapping", NSGoFileName)
	}
	root := doc.Content[0]
	m := mappingValue(root, key)
	if isNull(m) {
		deleteKey(root, key)
		m = nil
	}
	created := m == nil
	if created {
		m = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	} else if m.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("project: %s %s is not a mapping", NSGoFileName, key)
	}
	if err := edit(m); err != nil {
		return nil, err
	}
	switch {
	case created && len(m.Content) > 0:
		root.Content = append(root.Content, scalarNode(key), m)
	case created:
		// Nothing to write and nothing was there: hand the bytes back untouched.
		return nsgoYAML, nil
	case len(m.Content) == 0:
		deleteKey(root, key)
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(&doc); err != nil {
		_ = enc.Close()
		return nil, fmt.Errorf("project: encode %s: %w", NSGoFileName, err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("project: encode %s: %w", NSGoFileName, err)
	}
	return buf.Bytes(), nil
}

func scalarNode(v string) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: v}
}

// keyIndex is the index of key's key node in mapping m's content, or -1.
func keyIndex(m *yaml.Node, key string) int {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return i
		}
	}
	return -1
}

func mappingValue(m *yaml.Node, key string) *yaml.Node {
	if i := keyIndex(m, key); i >= 0 {
		return m.Content[i+1]
	}
	return nil
}

// isNull reports whether n is a null scalar, such as the value of a key written with nothing after it.
func isNull(n *yaml.Node) bool {
	return n != nil && n.Kind == yaml.ScalarNode && n.Tag == "!!null"
}

func deleteKey(m *yaml.Node, key string) {
	if i := keyIndex(m, key); i >= 0 {
		m.Content = slices.Delete(m.Content, i, i+2)
	}
}

// setScalar sets key to the string value in mapping m, keeping the value node's comments, or removes key when value is empty.
func setScalar(m *yaml.Node, key, value string) {
	if value == "" {
		deleteKey(m, key)
		return
	}
	i := keyIndex(m, key)
	if i < 0 {
		m.Content = append(m.Content, scalarNode(key), scalarNode(value))
		return
	}
	v := m.Content[i+1]
	*v = yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: value, LineComment: v.LineComment, HeadComment: v.HeadComment, FootComment: v.FootComment}
}

// setTargets sets build.targets in flow style, or removes it when targets is empty.
func setTargets(build *yaml.Node, targets []string) {
	if len(targets) == 0 {
		deleteKey(build, "targets")
		return
	}
	seq := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Style: yaml.FlowStyle}
	for _, t := range targets {
		seq.Content = append(seq.Content, scalarNode(t))
	}
	i := keyIndex(build, "targets")
	if i < 0 {
		build.Content = append(build.Content, scalarNode("targets"), seq)
		return
	}
	old := build.Content[i+1]
	seq.LineComment, seq.HeadComment, seq.FootComment = old.LineComment, old.HeadComment, old.FootComment
	build.Content[i+1] = seq
}
