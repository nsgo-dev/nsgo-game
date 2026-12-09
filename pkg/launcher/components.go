package launcher

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const (
	nsgoDocsBaseURL     = "https://nsgo.dev/docs/"
	awesomeNSGoUIAPIBase = "https://api.github.com/repos/yldm-tech/awesome-nsgo/contents/packages/catalog/data/ui"
	awesomeNSGoPlugAPIBase = "https://api.github.com/repos/yldm-tech/awesome-nsgo/contents/packages/catalog/data/plugins"
)

// ComponentKind categorizes an NSGo component catalog entry.
type ComponentKind string

const (
	// ComponentKindCopyable is an official `nsgo add` component copied into the app's source tree.
	ComponentKindCopyable ComponentKind = "component"
	// ComponentKindBuiltin is a built-in styled UI control in `github.com/nsgo-dev/nsgo/ui`.
	ComponentKindBuiltin ComponentKind = "builtin"
	// ComponentKindUI is an NSGo UI theme or icon library from awesome-nsgo.
	ComponentKindUI ComponentKind = "ui"
	// ComponentKindModule is a built-in NSGo package or external ecosystem module.
	ComponentKindModule ComponentKind = "module"
)

// NSGoComponent describes one NSGo copyable component, UI/icon kit, or module.
type NSGoComponent struct {
	ID            string            `json:"id"`
	Slug          string            `json:"slug"`
	Name          string            `json:"name"`
	Mark          string            `json:"mark,omitempty"`
	Author        string            `json:"author,omitempty"`
	Kind          ComponentKind     `json:"kind"`              // "component", "ui", "module"
	Official      bool              `json:"official"`
	Surface       string            `json:"surface"`           // "go", "tsx", "both"
	Package       string            `json:"package,omitempty"` // relative package inside github.com/nsgo-dev/nsgo (e.g. "ui/chat", "base/datatable")
	ModulePath    string            `json:"modulePath,omitempty"` // external Go module path (e.g. "github.com/oneo-me/nsgo-media")
	ImportPath    string            `json:"importPath,omitempty"` // full Go import path
	InstallSpec   string            `json:"installSpec,omitempty"` // argument to `nsgo add -y <spec>` (bare name for copyable or module path for external)
	Copyable      bool              `json:"copyable,omitempty"` // true for `nsgo add` copied components (tracked via nsgo-copy.yaml)
	Tags          []string          `json:"tags,omitempty"`
	Summary       map[string]string `json:"summary,omitempty"`
	DocsURL       string            `json:"docsURL,omitempty"`
	RepoURL       string            `json:"repoURL,omitempty"`
	Repo          string            `json:"repo,omitempty"`
	ScreenshotURL string            `json:"screenshotURL,omitempty"`
	Stars         int               `json:"stars,omitempty"`
	Added         string            `json:"added,omitempty"`
}

// ComponentsCatalog is a snapshot of NSGo components, UI kits, and modules.
type ComponentsCatalog struct {
	Source    string          `json:"source"`
	AsOf      string          `json:"asOf,omitempty"`
	FetchedAt time.Time       `json:"fetchedAt,omitempty"`
	Items     []NSGoComponent `json:"items"`
}

// InstalledComponentInfo records a component or module detected inside a local project directory.
type InstalledComponentInfo struct {
	Key        string `json:"key"`        // component name (nsgo-copy.yaml) or Go module path (go.mod)
	Copyable   bool   `json:"copyable"`   // true when backed by nsgo-copy.yaml
	Version    string `json:"version"`    // module_version or go.mod version
	RelDir     string `json:"relDir"`     // relative directory inside project for copied components
	AbsDir     string `json:"absDir"`     // absolute directory for copied components
	FileCount  int    `json:"fileCount"`  // number of files recorded in nsgo-copy.yaml
}

// ComponentsState summarizes the active ViewComponents filters, target project, and items.
type ComponentsState struct {
	Items             []NSGoComponent
	AllCount          int
	KindCounts        map[string]int
	Kind              string // "all", "component", "builtin", "ui", "module"
	Surface           string // "all", "go", "tsx"
	Query             string
	SelectedID        string
	Selected          NSGoComponent
	HasSelected       bool
	Readme            string
	ReadmeSource      string
	ReadmeLoading     bool
	TargetProjectID   string
	TargetProjectName string
	TargetProjectDir  string
	TargetProjects    []Project
	Installed         map[string]InstalledComponentInfo
	Loading           bool
	Loaded            bool
	BusyID            string // component ID currently running add/remove/diff, or "_diff_all"
	Error             string
	AsOf              string
	Source            string
}

// localizedSummary returns the best localized summary for lang.
func (c NSGoComponent) localizedSummary(lang Language) string {
	return pickAwesomeText(c.Summary, lang)
}

// installCommand returns the CLI command shown and copied for this component.
func (c NSGoComponent) installCommand() string {
	if c.InstallSpec != "" {
		return "go tool nsgo add " + c.InstallSpec
	}
	if c.ImportPath != "" {
		return `import "` + c.ImportPath + `"`
	}
	return ""
}

// installLookupKey returns the key used to check InstalledComponentInfo for this entry.
func (c NSGoComponent) installLookupKey() string {
	if c.Copyable && c.InstallSpec != "" {
		return c.InstallSpec
	}
	if c.ModulePath != "" {
		return c.ModulePath
	}
	return ""
}

type awesomeUIFile struct {
	Slug       string            `json:"slug"`
	Name       string            `json:"name"`
	Author     string            `json:"author"`
	Tag        string            `json:"tag"`
	Surface    string            `json:"surface"`
	Summary    map[string]string `json:"summary"`
	Repo       string            `json:"repo"`
	URL        string            `json:"url"`
	Homepage   string            `json:"homepage"`
	Screenshot string            `json:"screenshot"`
	Added      string            `json:"added"`
}

type awesomePluginFile struct {
	Slug     string            `json:"slug"`
	Name     string            `json:"name"`
	Mark     string            `json:"mark"`
	Official bool              `json:"official"`
	Surface  string            `json:"surface"`
	Package  string            `json:"package"`
	Import   string            `json:"import"`
	Tags     []string          `json:"tags"`
	Doc      string            `json:"doc"`
	Docs     string            `json:"docs"`
	Summary  map[string]string `json:"summary"`
	Added    string            `json:"added"`
}

// defaultNSGoRegistryComponents returns the 8 official copyable components from
// NSGo's built-in `cmd/nsgo/registry.yaml`, available immediately even offline.
func defaultNSGoRegistryComponents() []NSGoComponent {
	return []NSGoComponent{
		{
			ID:          "component:chat",
			Slug:        "chat",
			Name:        "Chat",
			Mark:        "Ch",
			Author:      "nsgo-dev",
			Kind:        ComponentKindCopyable,
			Official:    true,
			Surface:     "both",
			Package:     "ui/chat",
			ImportPath:  "github.com/nsgo-dev/nsgo/ui/chat",
			InstallSpec: "chat",
			Copyable:    true,
			Tags:        []string{"ai", "chat", "composer"},
			Summary: map[string]string{
				"zh-CN": "AI 对话视图组件：包含消息轮次、工具调用步骤、底部输入框、轮次操作与页内查找栏。",
				"en":    "Conversation view, composer, turn actions, tool-step activities, and find bar.",
			},
			DocsURL: "https://nsgo.dev/docs/ui/",
			RepoURL: "https://github.com/nsgo-dev/nsgo/tree/main/ui/chat",
			Repo:    "nsgo-dev/nsgo",
		},
		{
			ID:          "component:code-editor",
			Slug:        "code-editor",
			Name:        "Code Editor",
			Mark:        "Ed",
			Author:      "nsgo-dev",
			Kind:        ComponentKindCopyable,
			Official:    true,
			Surface:     "go",
			Package:     "ui/editor",
			ImportPath:  "github.com/nsgo-dev/nsgo/ui/editor",
			InstallSpec: "code-editor",
			Copyable:    true,
			Tags:        []string{"editor", "code", "syntax"},
			Summary: map[string]string{
				"zh-CN": "NSGo UI 风格的代码编辑器，基于 base/editor，支持行号、语法高亮与选区编辑。",
				"en":    "Code editor in NSGo UI's look, styled over base/editor with syntax highlighting.",
			},
			DocsURL: "https://nsgo.dev/docs/ui/",
			RepoURL: "https://github.com/nsgo-dev/nsgo/tree/main/ui/editor",
			Repo:    "nsgo-dev/nsgo",
		},
		{
			ID:          "component:commit-graph",
			Slug:        "commit-graph",
			Name:        "Commit Graph",
			Mark:        "Cg",
			Author:      "nsgo-dev",
			Kind:        ComponentKindCopyable,
			Official:    true,
			Surface:     "go",
			Package:     "ui/commitgraph",
			ImportPath:  "github.com/nsgo-dev/nsgo/ui/commitgraph",
			InstallSpec: "commit-graph",
			Copyable:    true,
			Tags:        []string{"git", "graph", "history"},
			Summary: map[string]string{
				"zh-CN": "Git 提交历史与分支拓扑图组件，基于 base/commitgraph，适合版本控制客户端。",
				"en":    "Commit list beside a revision graph, styled over base/commitgraph.",
			},
			DocsURL: "https://nsgo.dev/docs/ui/",
			RepoURL: "https://github.com/nsgo-dev/nsgo/tree/main/ui/commitgraph",
			Repo:    "nsgo-dev/nsgo",
		},
		{
			ID:          "component:diff-view",
			Slug:        "diff-view",
			Name:        "Diff View",
			Mark:        "Df",
			Author:      "nsgo-dev",
			Kind:        ComponentKindCopyable,
			Official:    true,
			Surface:     "go",
			Package:     "ui/diff",
			ImportPath:  "github.com/nsgo-dev/nsgo/ui/diff",
			InstallSpec: "diff-view",
			Copyable:    true,
			Tags:        []string{"diff", "git", "review"},
			Summary: map[string]string{
				"zh-CN": "代码差异对比视图，基于 base/diff，支持并排与统一 Diff 浏览。",
				"en":    "Diff view in NSGo UI's look, styled over base/diff for code review.",
			},
			DocsURL: "https://nsgo.dev/docs/ui/",
			RepoURL: "https://github.com/nsgo-dev/nsgo/tree/main/ui/diff",
			Repo:    "nsgo-dev/nsgo",
		},
		{
			ID:          "component:file-picker",
			Slug:        "file-picker",
			Name:        "File Picker",
			Mark:        "Fp",
			Author:      "nsgo-dev",
			Kind:        ComponentKindCopyable,
			Official:    true,
			Surface:     "go",
			Package:     "ui/filepicker",
			ImportPath:  "github.com/nsgo-dev/nsgo/ui/filepicker",
			InstallSpec: "file-picker",
			Copyable:    true,
			Tags:        []string{"files", "dialog", "browser"},
			Summary: map[string]string{
				"zh-CN": "模态文件与文件夹选择器，自带侧边栏、面包屑导航与筛选列表。",
				"en":    "Modal file and folder picker with sidebar, breadcrumbs, and filters.",
			},
			DocsURL: "https://nsgo.dev/docs/ui/",
			RepoURL: "https://github.com/nsgo-dev/nsgo/tree/main/ui/filepicker",
			Repo:    "nsgo-dev/nsgo",
		},
		{
			ID:          "component:flow-diagram",
			Slug:        "flow-diagram",
			Name:        "Flow Diagram",
			Mark:        "Fl",
			Author:      "nsgo-dev",
			Kind:        ComponentKindCopyable,
			Official:    true,
			Surface:     "go",
			Package:     "ui/flow",
			ImportPath:  "github.com/nsgo-dev/nsgo/ui/flow",
			InstallSpec: "flow-diagram",
			Copyable:    true,
			Tags:        []string{"flow", "canvas", "nodes"},
			Summary: map[string]string{
				"zh-CN": "有向流程图与节点卡片画布，基于 base/flow，适合工作流与节点编排。",
				"en":    "Directed flow diagram and node cards, styled over base/flow.",
			},
			DocsURL: "https://nsgo.dev/docs/ui/",
			RepoURL: "https://github.com/nsgo-dev/nsgo/tree/main/ui/flow",
			Repo:    "nsgo-dev/nsgo",
		},
		{
			ID:          "component:rich-editor",
			Slug:        "rich-editor",
			Name:        "Rich Editor",
			Mark:        "Re",
			Author:      "nsgo-dev",
			Kind:        ComponentKindCopyable,
			Official:    true,
			Surface:     "go",
			Package:     "ui/richeditor",
			ImportPath:  "github.com/nsgo-dev/nsgo/ui/richeditor",
			InstallSpec: "rich-editor",
			Copyable:    true,
			Tags:        []string{"markdown", "editor", "document"},
			Summary: map[string]string{
				"zh-CN": "富文本与文档编辑器，基于 base/richeditor，适配 NSGo UI 主题。",
				"en":    "Rich text editor in NSGo UI's look, styled over base/richeditor.",
			},
			DocsURL: "https://nsgo.dev/docs/ui/",
			RepoURL: "https://github.com/nsgo-dev/nsgo/tree/main/ui/richeditor",
			Repo:    "nsgo-dev/nsgo",
		},
		{
			ID:          "component:terminal",
			Slug:        "terminal",
			Name:        "Terminal",
			Mark:        "Tm",
			Author:      "nsgo-dev",
			Kind:        ComponentKindCopyable,
			Official:    true,
			Surface:     "go",
			Package:     "ui/terminal",
			ImportPath:  "github.com/nsgo-dev/nsgo/ui/terminal",
			InstallSpec: "terminal",
			Copyable:    true,
			Tags:        []string{"terminal", "pty", "shell"},
			Summary: map[string]string{
				"zh-CN": "嵌入式终端模拟器视图，基于 base/terminal，支持 ANSI 色彩与滚动缓冲。",
				"en":    "Terminal emulator view in NSGo UI's look, built on base/terminal.",
			},
			DocsURL: "https://nsgo.dev/docs/ui/",
			RepoURL: "https://github.com/nsgo-dev/nsgo/tree/main/ui/terminal",
			Repo:    "nsgo-dev/nsgo",
		},
	}
}

// defaultNSGoBuiltinUIComponents returns the 24 core built-in `nsgo/ui` interactive components
// shipped in `github.com/nsgo-dev/nsgo/ui` (and `nsgo/ui` for TSX apps).
func defaultNSGoBuiltinUIComponents() []NSGoComponent {
	mk := func(slug, name, symbol, docPath, zh, en string, tags ...string) NSGoComponent {
		docsURL := "https://nsgo.dev/gallery/"
		if docPath != "" {
			docsURL = "https://nsgo.dev/docs/" + docPath
		}
		return NSGoComponent{
			ID:         "builtin:" + slug,
			Slug:       slug,
			Name:       name,
			Author:     "nsgo-dev",
			Kind:       ComponentKindBuiltin,
			Official:   true,
			Surface:    "both",
			Package:    symbol,
			ImportPath: "github.com/nsgo-dev/nsgo/ui",
			Tags:       tags,
			Summary: map[string]string{
				"zh-CN": zh,
				"en":    en,
			},
			DocsURL: docsURL,
			RepoURL: "https://github.com/nsgo-dev/nsgo/tree/main/ui",
			Repo:    "nsgo-dev/nsgo",
		}
	}
	return []NSGoComponent{
		mk("ui-button", "Button & IconButton", "ui.Button", "ui/button/", "主要、次要、轮廓、幽灵与危险按钮，以及图标按钮与加载状态。", "Primary, secondary, outline, ghost, danger, and icon buttons.", "action", "button"),
		mk("ui-input", "Input & FormField", "ui.Input", "ui/input/", "带标签、辅助说明、校验错误提示与清空按钮的原生文本输入框。", "Text and password inputs with form labels, hints, and validation.", "form", "input"),
		mk("ui-select", "Select & Combobox", "ui.Select · ui.Combobox", "ui/select/", "下拉单选、可搜索组合框与多选标签选择器，支持完整键盘导航。", "Dropdown select and searchable single/multi-select combobox.", "form", "select"),
		mk("ui-command", "Command Palette", "ui.Command", "ui/", "支持模糊匹配、分组、快捷键提示的命令面板与 ⌘K 弹窗。", "Fuzzy-searchable command palette and ⌘K modal dialog.", "navigation", "search"),
		mk("ui-dialog", "Dialog & AlertDialog", "ui.Dialog", "ui/dialog/", "带背景遮罩、焦点陷阱和 ESC 关闭的模态对话框与危险确认弹窗。", "Modal dialog and destructive confirmation alert dialog.", "overlay", "modal"),
		mk("ui-sheet", "Sheet & Drawer", "ui.Sheet", "ui/dialog/", "从侧边或底部滑出的抽屉面板，适用于属性检查器与移动端操作表。", "Slide-over side and bottom sheet drawers for inspectors and forms.", "overlay", "drawer"),
		mk("ui-tabs", "Tabs & Segmented", "ui.Tabs", "ui/tabs/", "下划线标签页、分段控件与系统标签栏，带弹性滑动指示器。", "Underline tabs, segmented controls, and animated indicators.", "navigation", "tabs"),
		mk("ui-accordion", "Accordion & Collapsible", "ui.Accordion", "ui/", "带平滑弹簧展开动画的手风琴折叠分组与可折叠容器。", "Spring-animated collapsible disclosure sections and accordions.", "disclosure", "layout"),
		mk("ui-calendar", "Calendar & DatePicker", "ui.Calendar · ui.DatePicker", "ui/", "支持单日、日期范围选择与多月并排展示的本地化日历控件。", "Localized single/range month calendar and date picker.", "picker", "date"),
		mk("ui-timefield", "TimeField", "ui.TimeField", "ui/", "分段键盘编辑的小时、分钟与 12/24 小时制时间输入控件。", "Keyboard-segmented hour, minute, and AM/PM time input.", "picker", "time"),
		mk("ui-colorpicker", "ColorPicker", "ui.ColorPicker", "ui/", "HSB 色域画布、色相/透明度滑块、吸管取色与 HEX/RGBA 编辑。", "HSB color area, hue/alpha sliders, eyedropper, and RGBA/HEX fields.", "picker", "color"),
		mk("ui-emojipicker", "EmojiPicker", "ui.EmojiPicker", "ui/", "带分类导航、搜索过滤、肤色切换与最近使用的原生表情选择器。", "Searchable categorized emoji picker with skin tones and recents.", "picker", "emoji"),
		mk("ui-slider", "Slider & NumberInput", "ui.Slider · ui.NumberInput", "ui/slider/", "单滑块、区间双滑块与带步进微调按钮的数值输入框。", "Single/range slider and stepped numeric input field.", "form", "slider"),
		mk("ui-controls", "Switch, Checkbox & Radio", "ui.Switch · ui.Checkbox", "ui/switch/", "开关、三态复选框与单选组，内置无障碍语义与键盘操作。", "Switches, tri-state checkboxes, and radio button groups.", "form", "toggle"),
		mk("ui-otpinput", "OTPInput", "ui.OTPInput", "ui/", "分段格子验证码输入框，支持自动跳格、粘贴拆分与掩码模式。", "Segmented verification code input with paste split and masking.", "form", "otp"),
		mk("ui-taginput", "TagInput & Rating", "ui.TagInput · ui.Rating", "ui/", "可增删芯片标签输入框与支持键盘/鼠标评分的星级控件。", "Editable chip tag input and interactive star rating control.", "form", "tags"),
		mk("ui-menu", "Menu & ContextMenu", "ui.Menu · ui.ContextMenu", "ui/menu/", "下拉菜单、右键上下文菜单与多级子菜单，支持图标与快捷键。", "Dropdown menus, context menus, and nested submenus with shortcuts.", "overlay", "menu"),
		mk("ui-popover", "Popover, HoverCard & Tooltip", "ui.Popover · ui.Tooltip", "ui/", "自动防溢出翻转的锚点浮层、悬停卡片与延迟提示气泡。", "Edge-flipping anchored popovers, rich hover cards, and tooltips.", "overlay", "tooltip"),
		mk("ui-tree", "Tree View", "ui.Tree", "ui/list/", "虚拟化层级树视图，支持节点展开折叠、多选与键盘方向导航。", "Virtualized hierarchical tree with expand/collapse and keyboard nav.", "collection", "tree"),
		mk("ui-carousel", "Carousel", "ui.Carousel", "ui/", "支持惯性吸附、循环滚动与指示点的横向轮播容器。", "Smooth horizontal snapping carousel with loop and indicators.", "display", "carousel"),
		mk("ui-imagecompare", "ImageCompare", "ui.ImageCompare", "ui/", "可拖动分割线的前后画质对比视图，支持横向与纵向模式。", "Draggable before/after split-handle image comparison view.", "display", "media"),
		mk("ui-avatar-badge", "Avatar, Badge & Breadcrumbs", "ui.AvatarGroup · ui.Badge", "ui/", "头像堆叠组、状态徽章与层级面包屑导航条。", "Avatar stacks, status badges, and hierarchical breadcrumb trails.", "display", "navigation"),
		mk("ui-progress", "Progress, Ring, Meter & Skeleton", "ui.Progress · ui.Skeleton", "ui/", "线性进度条、环形进度、仪表量表、加载指示器与骨架屏占位。", "Linear/ring progress, meters, spinners, and loading skeletons.", "feedback", "loading"),
		mk("ui-pagination", "Pagination & Toolbar", "ui.Pagination · ui.Toolbar", "ui/", "页码分页控件、无障碍工具栏与切换按钮组。", "Page navigation controls, accessible toolbars, and toggle groups.", "navigation", "toolbar"),
	}
}

func parseAwesomeUIJSON(raw []byte, score *awesomeScoreEntry, siteBase string) (NSGoComponent, error) {
	var doc awesomeUIFile
	if err := json.Unmarshal(raw, &doc); err != nil {
		return NSGoComponent{}, err
	}
	if doc.Slug == "" || doc.Name == "" {
		return NSGoComponent{}, fmt.Errorf("missing slug or name")
	}
	base := strings.TrimRight(siteBase, "/")
	if base == "" {
		base = awesomeNSGoSiteURL
	}
	surface := strings.TrimSpace(doc.Surface)
	if surface == "" {
		surface = "go"
	}
	isCoreNSGo := strings.EqualFold(strings.TrimSpace(doc.Repo), "nsgo-dev/nsgo")
	official := isCoreNSGo || strings.HasPrefix(strings.ToLower(strings.TrimSpace(doc.Repo)), "nsgo-dev/")

	comp := NSGoComponent{
		ID:       "ui:" + doc.Slug,
		Slug:     doc.Slug,
		Name:     doc.Name,
		Mark:     componentMarkFromName(doc.Name),
		Author:   doc.Author,
		Kind:     ComponentKindUI,
		Official: official,
		Surface:  surface,
		Summary:  doc.Summary,
		DocsURL:  strings.TrimSpace(doc.Homepage),
		RepoURL:  strings.TrimSpace(doc.URL),
		Repo:     strings.TrimSpace(doc.Repo),
		Added:    doc.Added,
	}
	if doc.Tag != "" {
		comp.Tags = []string{doc.Tag}
	}
	if doc.Screenshot != "" {
		comp.ScreenshotURL = base + "/shots/" + doc.Screenshot
	}
	if isCoreNSGo {
		comp.Package = "ui"
		comp.ImportPath = "github.com/nsgo-dev/nsgo/ui"
	} else if comp.Repo != "" && strings.Contains(comp.Repo, "/") {
		comp.ModulePath = "github.com/" + comp.Repo
		comp.ImportPath = comp.ModulePath
		comp.InstallSpec = comp.ModulePath
	}
	if comp.DocsURL == "" {
		comp.DocsURL = comp.RepoURL
	}
	if score != nil {
		comp.Stars = score.Stars
	}
	return comp, nil
}

func parseAwesomePluginJSON(raw []byte, score *awesomeScoreEntry) (NSGoComponent, error) {
	var doc awesomePluginFile
	if err := json.Unmarshal(raw, &doc); err != nil {
		return NSGoComponent{}, err
	}
	if doc.Slug == "" || doc.Name == "" {
		return NSGoComponent{}, fmt.Errorf("missing slug or name")
	}
	surface := strings.TrimSpace(doc.Surface)
	if surface == "" {
		surface = "go"
	}
	mark := strings.TrimSpace(doc.Mark)
	if mark == "" {
		mark = componentMarkFromName(doc.Name)
	}
	comp := NSGoComponent{
		ID:       "module:" + doc.Slug,
		Slug:     doc.Slug,
		Name:     doc.Name,
		Mark:     mark,
		Kind:     ComponentKindModule,
		Official: doc.Official,
		Surface:  surface,
		Package:  strings.TrimSpace(doc.Package),
		Tags:     doc.Tags,
		Summary:  doc.Summary,
		Added:    doc.Added,
	}
	if doc.Official {
		comp.Author = "nsgo-dev"
	}
	if imp := strings.TrimSpace(doc.Import); imp != "" {
		comp.ModulePath = imp
		comp.ImportPath = imp
		comp.InstallSpec = imp
		if strings.HasPrefix(imp, "github.com/") {
			parts := strings.Split(strings.TrimPrefix(imp, "github.com/"), "/")
			if len(parts) >= 2 {
				comp.Repo = parts[0] + "/" + parts[1]
				comp.RepoURL = "https://github.com/" + comp.Repo
				if comp.Author == "" {
					comp.Author = parts[0]
				}
			}
		}
	} else if comp.Package != "" {
		comp.ImportPath = "github.com/nsgo-dev/nsgo/" + strings.TrimLeft(comp.Package, "/")
		comp.Repo = "nsgo-dev/nsgo"
		comp.RepoURL = "https://github.com/nsgo-dev/nsgo/tree/main/" + strings.TrimLeft(comp.Package, "/")
	}
	switch {
	case strings.TrimSpace(doc.Docs) != "":
		comp.DocsURL = strings.TrimSpace(doc.Docs)
	case strings.TrimSpace(doc.Doc) != "":
		comp.DocsURL = nsgoDocsBaseURL + strings.TrimLeft(strings.TrimSpace(doc.Doc), "/")
	default:
		comp.DocsURL = comp.RepoURL
	}
	if score != nil {
		comp.Stars = score.Stars
	}
	return comp, nil
}

func componentMarkFromName(name string) string {
	words := strings.Fields(name)
	if len(words) >= 2 {
		r1 := []rune(words[0])
		r2 := []rune(words[1])
		if len(r1) > 0 && len(r2) > 0 {
			return strings.ToUpper(string(r1[0])) + strings.ToLower(string(r2[0]))
		}
	}
	r := []rune(strings.TrimSpace(name))
	if len(r) >= 2 {
		return strings.ToUpper(string(r[0])) + strings.ToLower(string(r[1]))
	}
	if len(r) == 1 {
		return strings.ToUpper(string(r[0]))
	}
	return "NS"
}

// mergeNSGoComponents merges copyable registry components, awesome-nsgo UI kits,
// and awesome-nsgo modules, enriching copyable components with any matching
// awesome-nsgo metadata instead of duplicating them.
func mergeNSGoComponents(copyables, uiKits, modules []NSGoComponent) []NSGoComponent {
	out := make([]NSGoComponent, 0, len(copyables)+len(uiKits)+len(modules))
	byPkg := make(map[string]int, len(copyables))
	byID := make(map[string]bool, len(copyables)+len(uiKits)+len(modules))

	for _, c := range copyables {
		if byID[c.ID] {
			continue
		}
		byID[c.ID] = true
		if c.Package != "" {
			byPkg[c.Package] = len(out)
		}
		out = append(out, c)
	}
	for _, u := range uiKits {
		if byID[u.ID] {
			continue
		}
		byID[u.ID] = true
		out = append(out, u)
	}
	for _, m := range modules {
		if m.Package != "" {
			if idx, dup := byPkg[m.Package]; dup {
				// Enrich the copyable component with richer awesome-nsgo metadata.
				existing := out[idx]
				if len(m.Summary) > len(existing.Summary) {
					existing.Summary = m.Summary
				}
				if len(m.Tags) > 0 {
					existing.Tags = m.Tags
				}
				if m.Surface == "both" {
					existing.Surface = "both"
				}
				if m.DocsURL != "" && existing.DocsURL == "https://nsgo.dev/docs/ui/" {
					existing.DocsURL = m.DocsURL
				}
				out[idx] = existing
				continue
			}
		}
		if byID[m.ID] {
			continue
		}
		byID[m.ID] = true
		out = append(out, m)
	}
	return out
}

// parseNSGoAddListOutput parses `go tool nsgo add -list` lines into extra copyable components.
func parseNSGoAddListOutput(output string) []NSGoComponent {
	var out []NSGoComponent
	inComponents := false
	for _, rawLine := range strings.Split(output, "\n") {
		line := strings.TrimRight(rawLine, "\r")
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		lower := strings.ToLower(trimmed)
		if strings.HasPrefix(lower, "components:") {
			inComponents = true
			continue
		}
		if strings.HasSuffix(lower, ":") && !strings.HasPrefix(line, " ") && !strings.HasPrefix(line, "\t") {
			inComponents = false
			continue
		}
		if !inComponents {
			continue
		}
		// Format: "  chat          ui/chat         Conversation view, composer..."
		fields := strings.Fields(trimmed)
		if len(fields) < 2 {
			continue
		}
		name := fields[0]
		pkg := fields[1]
		desc := ""
		if len(fields) >= 3 {
			// Preserve original spacing of the description after the second token.
			idx := strings.Index(trimmed, pkg)
			if idx >= 0 {
				desc = strings.TrimSpace(trimmed[idx+len(pkg):])
			}
		}
		out = append(out, NSGoComponent{
			ID:          "component:" + name,
			Slug:        name,
			Name:        titleFromSlug(name),
			Mark:        componentMarkFromName(titleFromSlug(name)),
			Author:      "nsgo-dev",
			Kind:        ComponentKindCopyable,
			Official:    true,
			Surface:     "go",
			Package:     pkg,
			ImportPath:  "github.com/nsgo-dev/nsgo/" + strings.TrimLeft(pkg, "/"),
			InstallSpec: name,
			Copyable:    true,
			Summary:     map[string]string{"en": desc},
			DocsURL:     "https://nsgo.dev/docs/ui/",
			RepoURL:     "https://github.com/nsgo-dev/nsgo/tree/main/" + strings.TrimLeft(pkg, "/"),
			Repo:        "nsgo-dev/nsgo",
		})
	}
	return out
}

func titleFromSlug(slug string) string {
	parts := strings.Split(slug, "-")
	for i, p := range parts {
		if len(p) > 0 {
			r := []rune(p)
			parts[i] = strings.ToUpper(string(r[0])) + string(r[1:])
		}
	}
	return strings.Join(parts, " ")
}

func (l *Launcher) allComponentsLocked() []NSGoComponent {
	baseItems := l.components
	if len(baseItems) == 0 {
		baseItems = defaultNSGoRegistryComponents()
	}
	hasBuiltin := false
	for _, it := range baseItems {
		if it.Kind == ComponentKindBuiltin {
			hasBuiltin = true
			break
		}
	}
	if !hasBuiltin {
		combined := make([]NSGoComponent, 0, len(baseItems)+24)
		combined = append(combined, baseItems...)
		combined = append(combined, defaultNSGoBuiltinUIComponents()...)
		baseItems = combined
	}
	return baseItems
}

// Components returns the filtered NSGo components view state, including target project info and installed map.
func (l *Launcher) Components() ComponentsState {
	l.mu.Lock()
	defer l.mu.Unlock()

	kind := l.componentKind
	if kind == "" {
		kind = string(ComponentKindModule)
	}
	surface := l.componentSurface
	if surface == "" {
		surface = "all"
	}
	q := strings.ToLower(strings.TrimSpace(l.componentQuery))

	baseItems := l.allComponentsLocked()

	kindCounts := map[string]int{
		string(ComponentKindCopyable): 0,
		string(ComponentKindBuiltin):  0,
		string(ComponentKindUI):       0,
		string(ComponentKindModule):   0,
	}

	var filtered []NSGoComponent
	for _, c := range baseItems {
		if surface != "all" {
			if c.Surface != "both" && c.Surface != surface {
				continue
			}
		}
		kindCounts[string(c.Kind)]++
		if kind != "all" && string(c.Kind) != kind {
			continue
		}
		if q != "" {
			hay := strings.ToLower(strings.Join([]string{
				c.Name, c.Slug, c.Author, c.Package, c.ModulePath, c.ImportPath, c.InstallSpec,
				strings.Join(c.Tags, " "),
				c.Summary["zh-CN"], c.Summary["en"],
			}, " "))
			if !strings.Contains(hay, q) {
				continue
			}
		}
		filtered = append(filtered, c)
	}

	// Deterministic curated showcase order:
	// - UI kits: by stars descending
	// - Copyable components: flagship order
	// - Modules: visual UI/platform showcase modules first, developer/code utilities after
	moduleShowcaseOrder := map[string]int{
		"datatable":   1,
		"plot":        2,
		"dock":        3,
		"lucide":      4,
		"widget":      5,
		"mobile":      6,
		"desktop":     7,
		"nsgo-media":  8,
		"textview":    9,
		"flow":        10,
		"diagram":     11,
		"richeditor":  12,
		"microphone":  13,
		"toast":       14,
		"updater":     15,
		"i18n":        16,
		"formula":     17,
		"tsx":         18,
		"editor":      19,
		"diff":        20,
		"commitgraph": 21,
		"terminal":    22,
		"highlight":   23,
		"nsgotest":    24,
	}
	kindRank := func(k ComponentKind) int {
		switch k {
		case ComponentKindModule:
			return 0
		case ComponentKindBuiltin:
			return 1
		case ComponentKindUI:
			return 2
		default:
			return 3
		}
	}
	builtinOrder := map[string]int{}
	for idx, bc := range defaultNSGoBuiltinUIComponents() {
		builtinOrder[bc.Slug] = idx + 1
	}
	slices.SortFunc(filtered, func(a, b NSGoComponent) int {
		if ra, rb := kindRank(a.Kind), kindRank(b.Kind); ra != rb {
			return ra - rb
		}
		if a.Kind == ComponentKindBuiltin {
			if oa, ob := builtinOrder[a.Slug], builtinOrder[b.Slug]; oa != ob {
				return oa - ob
			}
		}
		if a.Kind == ComponentKindUI && a.Stars != b.Stars {
			return b.Stars - a.Stars
		}
		if a.Kind == ComponentKindModule {
			oa, oka := moduleShowcaseOrder[a.Slug]
			ob, okb := moduleShowcaseOrder[b.Slug]
			if !oka {
				oa = 100
			}
			if !okb {
				ob = 100
			}
			if oa != ob {
				return oa - ob
			}
		}
		if a.Official != b.Official {
			if a.Official {
				return -1
			}
			return 1
		}
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})

	// Build target projects list (App projects first, then Game projects).
	targets := make([]Project, 0, len(l.projects))
	for _, p := range l.projects {
		if strings.TrimSpace(p.Path) != "" && p.Kind.Effective() == ProjectKindApp {
			targets = append(targets, p)
		}
	}
	for _, p := range l.projects {
		if strings.TrimSpace(p.Path) != "" && p.Kind.Effective() != ProjectKindApp {
			targets = append(targets, p)
		}
	}

	targetID := l.componentTargetProjID
	var targetName, targetDir string
	foundTarget := false
	for _, p := range targets {
		if p.ID == targetID {
			targetName = p.Name
			targetDir = p.Path
			foundTarget = true
			break
		}
	}
	if !foundTarget && len(targets) > 0 {
		targetID = targets[0].ID
		targetName = targets[0].Name
		targetDir = targets[0].Path
	}

	installedCopy := make(map[string]InstalledComponentInfo, len(l.componentInstalled))
	for k, v := range l.componentInstalled {
		installedCopy[k] = v
	}

	var (
		selComp       NSGoComponent
		hasSel        bool
		readmeText    string
		readmeSource  string
		readmeLoading bool
	)
	if l.componentSelID != "" {
		for _, c := range baseItems {
			if c.ID == l.componentSelID || c.Slug == l.componentSelID {
				selComp = c
				hasSel = true
				break
			}
		}
		if hasSel {
			cacheKey := selComp.ID + ":" + string(l.cfg.Language)
			if ent, ok := l.componentReadmes[cacheKey]; ok {
				readmeText = ent.Markdown
				readmeSource = ent.Source
				readmeLoading = ent.Loading
			}
			if strings.TrimSpace(readmeText) == "" {
				readmeText = componentDefaultReadme(selComp, l.cfg.Language)
			}
			if readmeSource == "" {
				if selComp.Repo != "" && !strings.EqualFold(selComp.Repo, "nsgo-dev/nsgo") {
					readmeSource = "github.com/" + selComp.Repo
				} else {
					readmeSource = "NSGo SDK · README.md"
				}
			}
		}
	}

	return ComponentsState{
		Items:             filtered,
		AllCount:          len(baseItems),
		KindCounts:        kindCounts,
		Kind:              kind,
		Surface:           surface,
		Query:             l.componentQuery,
		SelectedID:        selComp.ID,
		Selected:          selComp,
		HasSelected:       hasSel,
		Readme:            readmeText,
		ReadmeSource:      readmeSource,
		ReadmeLoading:     readmeLoading,
		TargetProjectID:   targetID,
		TargetProjectName: targetName,
		TargetProjectDir:  targetDir,
		TargetProjects:    targets,
		Installed:         installedCopy,
		Loading:           l.componentsLoading,
		Loaded:            l.componentsLoaded,
		BusyID:            l.componentBusyID,
		Error:             l.componentsErr,
		AsOf:              l.componentsAsOf,
		Source:            l.componentsSource,
	}
}

// RefreshComponents loads NSGo components from disk cache immediately and refreshes
// live from `nsgo add -list` and awesome-nsgo (`ui/` and `plugins/`).
func (l *Launcher) RefreshComponents(force bool) {
	l.mu.Lock()
	fn := l.hooks.FetchNSGoComponents
	async := l.asyncHooks
	alreadyLoaded := l.componentsLoaded
	if l.componentsLoading {
		l.mu.Unlock()
		return
	}
	if !force && alreadyLoaded && time.Since(l.componentsFetched) < 10*time.Minute {
		l.mu.Unlock()
		return
	}
	if fn == nil {
		if len(l.components) == 0 {
			l.components = defaultNSGoRegistryComponents()
		}
		l.componentsLoaded = true
		l.componentsSource = "builtin-registry"
		subs := l.bumpLocked()
		l.mu.Unlock()
		l.notify(subs)
		return
	}
	if !alreadyLoaded {
		if cached, err := fn(true); err == nil && len(cached.Items) > 0 {
			l.components = cached.Items
			l.componentsAsOf = cached.AsOf
			l.componentsSource = cached.Source
			l.componentsLoaded = true
		} else if len(l.components) == 0 {
			l.components = defaultNSGoRegistryComponents()
		}
	}
	l.componentsLoading = true
	l.componentsErr = ""
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)

	run := func() {
		cat, err := fn(false)
		l.mu.Lock()
		l.componentsLoading = false
		if err != nil {
			l.componentsErr = err.Error()
			if len(l.components) == 0 {
				l.components = defaultNSGoRegistryComponents()
			}
		} else {
			if len(cat.Items) > 0 {
				l.components = cat.Items
			}
			l.componentsAsOf = cat.AsOf
			l.componentsSource = cat.Source
			l.componentsFetched = time.Now()
			l.componentsLoaded = true
			l.componentsErr = ""
		}
		subs := l.bumpLocked()
		l.mu.Unlock()
		l.notify(subs)
	}
	if async {
		go run()
	} else {
		run()
	}
}

// RefreshTargetProjectComponents scans the active target project on disk for
// installed copied components (`nsgo-copy.yaml`) and Go module requires (`go.mod`).
func (l *Launcher) RefreshTargetProjectComponents() {
	l.mu.Lock()
	inspectFn := l.hooks.InspectProjectComponents
	async := l.asyncHooks
	targetID := l.componentTargetProjID
	var targetDir string
	if targetID != "" {
		if p := l.findProjectLocked(targetID); p != nil && strings.TrimSpace(p.Path) != "" {
			targetDir = p.Path
		}
	}
	if targetDir == "" {
		for _, p := range l.projects {
			if strings.TrimSpace(p.Path) != "" && p.Kind.Effective() == ProjectKindApp {
				l.componentTargetProjID = p.ID
				targetID = p.ID
				targetDir = p.Path
				break
			}
		}
	}
	if targetDir == "" {
		for _, p := range l.projects {
			if strings.TrimSpace(p.Path) != "" {
				l.componentTargetProjID = p.ID
				targetID = p.ID
				targetDir = p.Path
				break
			}
		}
	}
	if inspectFn == nil || targetDir == "" {
		l.componentInstalled = nil
		subs := l.bumpLocked()
		l.mu.Unlock()
		l.notify(subs)
		return
	}
	l.mu.Unlock()

	run := func() {
		found := inspectFn(targetDir)
		l.mu.Lock()
		if l.componentTargetProjID == targetID {
			l.componentInstalled = found
		}
		subs := l.bumpLocked()
		l.mu.Unlock()
		l.notify(subs)
	}
	if async {
		go run()
	} else {
		run()
	}
}

// SetComponentKind selects the active category filter ("all", "component", "ui", "module").
func (l *Launcher) SetComponentKind(kind string) {
	l.mu.Lock()
	l.componentKind = kind
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// SetComponentSurface selects the surface filter ("all", "go", "tsx").
func (l *Launcher) SetComponentSurface(surface string) {
	l.mu.Lock()
	l.componentSurface = surface
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// SetComponentQuery updates the search query in ViewComponents.
func (l *Launcher) SetComponentQuery(q string) {
	l.mu.Lock()
	l.componentQuery = q
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// SetComponentTargetProject chooses which workspace project receives `nsgo add` / `remove` / `diff`.
func (l *Launcher) SetComponentTargetProject(projectID string) {
	l.mu.Lock()
	l.componentTargetProjID = projectID
	l.componentInstalled = nil
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
	l.RefreshTargetProjectComponents()
}

// OpenComponentDetail opens the detail & README view for a component ID or slug.
func (l *Launcher) OpenComponentDetail(id string) {
	l.mu.Lock()
	var comp NSGoComponent
	found := false
	for _, c := range l.allComponentsLocked() {
		if c.ID == id || c.Slug == id {
			comp = c
			found = true
			break
		}
	}
	if !found {
		l.mu.Unlock()
		return
	}
	l.componentSelID = comp.ID
	lang := l.cfg.Language
	cacheKey := comp.ID + ":" + string(lang)
	if l.componentReadmes == nil {
		l.componentReadmes = make(map[string]componentReadmeEntry)
	}
	ent, hasEntry := l.componentReadmes[cacheKey]
	if !hasEntry || strings.TrimSpace(ent.Markdown) == "" {
		ent.Markdown = componentDefaultReadme(comp, lang)
		if comp.Repo != "" && !strings.EqualFold(comp.Repo, "nsgo-dev/nsgo") {
			ent.Source = "github.com/" + comp.Repo
		} else {
			ent.Source = "NSGo SDK · README.md"
		}
	}
	fetchFn := l.hooks.FetchComponentReadme
	async := l.asyncHooks
	needFetch := fetchFn != nil && !hasEntry
	if needFetch {
		ent.Loading = true
	}
	l.componentReadmes[cacheKey] = ent
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)

	if !needFetch {
		return
	}
	run := func() {
		md, src, err := fetchFn(comp, lang)
		l.mu.Lock()
		if l.componentReadmes == nil {
			l.componentReadmes = make(map[string]componentReadmeEntry)
		}
		cur := l.componentReadmes[cacheKey]
		cur.Loading = false
		if err == nil && strings.TrimSpace(md) != "" {
			cur.Markdown = md
			if src != "" {
				cur.Source = src
			}
		}
		l.componentReadmes[cacheKey] = cur
		subs := l.bumpLocked()
		l.mu.Unlock()
		l.notify(subs)
	}
	if async {
		go run()
	} else {
		run()
	}
}

// CloseComponentDetail returns from the component README detail view to the grid.
func (l *Launcher) CloseComponentDetail() {
	l.mu.Lock()
	if l.componentSelID == "" {
		l.mu.Unlock()
		return
	}
	l.componentSelID = ""
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

func (l *Launcher) resolveComponentAndTargetLocked(id string) (NSGoComponent, Project, bool, bool) {
	var comp NSGoComponent
	foundComp := false
	list := l.allComponentsLocked()
	for _, c := range list {
		if c.ID == id || c.Slug == id {
			comp = c
			foundComp = true
			break
		}
	}
	var proj Project
	foundProj := false
	if l.componentTargetProjID != "" {
		if p := l.findProjectLocked(l.componentTargetProjID); p != nil && strings.TrimSpace(p.Path) != "" {
			proj = *p
			foundProj = true
		}
	}
	if !foundProj {
		for _, p := range l.projects {
			if strings.TrimSpace(p.Path) != "" && p.Kind.Effective() == ProjectKindApp {
				proj = p
				l.componentTargetProjID = p.ID
				foundProj = true
				break
			}
		}
	}
	if !foundProj {
		for _, p := range l.projects {
			if strings.TrimSpace(p.Path) != "" {
				proj = p
				l.componentTargetProjID = p.ID
				foundProj = true
				break
			}
		}
	}
	return comp, proj, foundComp, foundProj
}

// AddComponentToProject executes `go tool nsgo add -y <spec>` for component id in the selected target project.
func (l *Launcher) AddComponentToProject(id string) {
	l.mu.Lock()
	if l.componentBusyID != "" {
		l.mu.Unlock()
		return
	}
	comp, proj, okComp, okProj := l.resolveComponentAndTargetLocked(id)
	runFn := l.hooks.RunNSGoComponentOp
	async := l.asyncHooks
	if !okComp {
		l.mu.Unlock()
		return
	}
	if comp.InstallSpec == "" {
		l.mu.Unlock()
		l.CopySnippet("comp:"+comp.ID, comp.ImportPath)
		return
	}
	if !okProj {
		l.toast = l.trLocked("请先新建或导入一个 NSGo 项目", "Create or import an NSGo project first")
		subs := l.bumpLocked()
		l.mu.Unlock()
		l.notify(subs)
		return
	}
	if runFn == nil {
		l.toast = l.trLocked("当前平台不支持执行 nsgo add", "nsgo add is unavailable on this platform")
		subs := l.bumpLocked()
		l.mu.Unlock()
		l.notify(subs)
		return
	}
	l.componentBusyID = comp.ID
	l.showLog = true
	l.logs = append(l.logs, LogEntry{Level: LogAccent, Text: fmt.Sprintf("$ go tool nsgo add -y %s  (%s)", comp.InstallSpec, proj.Name)})
	l.toast = fmt.Sprintf(l.trLocked("正在向 %s 添加 %s…", "Adding %s to %s…"), proj.Name, comp.Name)
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)

	run := func() {
		err := runFn(proj.Path, "add", comp.InstallSpec, l.AppendLog)
		l.mu.Lock()
		l.componentBusyID = ""
		if err != nil {
			l.logs = append(l.logs, LogEntry{Level: LogError, Text: fmt.Sprintf("nsgo add %s failed: %v", comp.InstallSpec, err)})
			l.toast = fmt.Sprintf(l.trLocked("添加 %s 失败", "Failed to add %s"), comp.Name)
		} else {
			l.logs = append(l.logs, LogEntry{Level: LogSuccess, Text: fmt.Sprintf("added %s to %s", comp.InstallSpec, proj.Name)})
			l.toast = fmt.Sprintf(l.trLocked("已将 %s 添加到 %s", "Added %s to %s"), comp.Name, proj.Name)
		}
		subs := l.bumpLocked()
		l.mu.Unlock()
		l.notify(subs)
		l.RefreshTargetProjectComponents()
	}
	if async {
		go run()
	} else {
		run()
	}
}

// RemoveComponentFromProject executes `go tool nsgo remove -y <module>` for an external Go module in the target project.
func (l *Launcher) RemoveComponentFromProject(id string) {
	l.mu.Lock()
	if l.componentBusyID != "" {
		l.mu.Unlock()
		return
	}
	comp, proj, okComp, okProj := l.resolveComponentAndTargetLocked(id)
	runFn := l.hooks.RunNSGoComponentOp
	async := l.asyncHooks
	if !okComp || !okProj || comp.Copyable || comp.ModulePath == "" || runFn == nil {
		l.mu.Unlock()
		return
	}
	l.componentBusyID = comp.ID
	l.showLog = true
	l.logs = append(l.logs, LogEntry{Level: LogAccent, Text: fmt.Sprintf("$ go tool nsgo remove -y %s  (%s)", comp.ModulePath, proj.Name)})
	l.toast = fmt.Sprintf(l.trLocked("正在从 %s 移除 %s…", "Removing %s from %s…"), proj.Name, comp.Name)
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)

	run := func() {
		err := runFn(proj.Path, "remove", comp.ModulePath, l.AppendLog)
		l.mu.Lock()
		l.componentBusyID = ""
		if err != nil {
			l.logs = append(l.logs, LogEntry{Level: LogError, Text: fmt.Sprintf("nsgo remove %s failed: %v", comp.ModulePath, err)})
			l.toast = fmt.Sprintf(l.trLocked("移除 %s 失败（可能仍被代码引用）", "Failed to remove %s (may still be imported)"), comp.Name)
		} else {
			l.logs = append(l.logs, LogEntry{Level: LogSuccess, Text: fmt.Sprintf("removed %s from %s", comp.ModulePath, proj.Name)})
			l.toast = fmt.Sprintf(l.trLocked("已从 %s 移除 %s", "Removed %s from %s"), comp.Name, proj.Name)
		}
		subs := l.bumpLocked()
		l.mu.Unlock()
		l.notify(subs)
		l.RefreshTargetProjectComponents()
	}
	if async {
		go run()
	} else {
		run()
	}
}

// DiffProjectComponents executes `go tool nsgo diff [spec]` in the target project and shows the diff in Build Log.
func (l *Launcher) DiffProjectComponents(spec string) {
	l.mu.Lock()
	if l.componentBusyID != "" {
		l.mu.Unlock()
		return
	}
	_, proj, _, okProj := l.resolveComponentAndTargetLocked("")
	runFn := l.hooks.RunNSGoComponentOp
	async := l.asyncHooks
	if !okProj {
		l.toast = l.trLocked("请先选择一个目标项目", "Select a target project first")
		subs := l.bumpLocked()
		l.mu.Unlock()
		l.notify(subs)
		return
	}
	if runFn == nil {
		l.mu.Unlock()
		return
	}
	busyKey := "_diff_all"
	cmdText := fmt.Sprintf("$ go tool nsgo diff  (%s)", proj.Name)
	if spec != "" {
		busyKey = "component:" + spec
		cmdText = fmt.Sprintf("$ go tool nsgo diff %s  (%s)", spec, proj.Name)
	}
	l.componentBusyID = busyKey
	l.showLog = true
	l.logs = append(l.logs, LogEntry{Level: LogAccent, Text: cmdText})
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)

	run := func() {
		err := runFn(proj.Path, "diff", spec, l.AppendLog)
		l.mu.Lock()
		l.componentBusyID = ""
		if err != nil {
			l.logs = append(l.logs, LogEntry{Level: LogError, Text: fmt.Sprintf("nsgo diff failed: %v", err)})
			l.toast = l.trLocked("检查组件差异失败", "Component diff failed")
		} else {
			l.logs = append(l.logs, LogEntry{Level: LogSuccess, Text: "nsgo diff completed"})
			l.toast = l.trLocked("差异检查已输出到构建日志", "Component diff written to Build Log")
		}
		subs := l.bumpLocked()
		l.mu.Unlock()
		l.notify(subs)
	}
	if async {
		go run()
	} else {
		run()
	}
}

// RevealInstalledComponent opens the copied component directory in the OS file manager.
func (l *Launcher) RevealInstalledComponent(key string) {
	l.mu.Lock()
	info, ok := l.componentInstalled[key]
	reveal := l.hooks.RevealPath
	l.mu.Unlock()
	if !ok || info.AbsDir == "" || reveal == nil {
		return
	}
	_ = reveal(filepath.Clean(info.AbsDir))
}
