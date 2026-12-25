package launcher

import (
	"fmt"
	"regexp"
	"strings"
)

type componentReadmeEntry struct {
	Markdown string
	Source   string
	Loading  bool
}

type componentReadmeSpec struct {
	GoCode   string
	TSXCode  string
	Features []string // zh-CN
	FeatEN   []string // en
}

var componentReadmeSpecs = map[string]componentReadmeSpec{
	// --- 8 Copyable `nsgo add` Components ---
	"chat": {
		GoCode: `import "yourapp/ui/chat"

conv := chat.NewConversationState(cx)
draft := core.NewSignal(cx, "")

chat.Conversation{
	State: conv,
	Turns: []core.Node{
		chat.Turn{
			Status:   func() chat.Status { return chat.Completed },
			User:     chat.Author{Name: "You"},
			Agent:    chat.Author{Name: "Assistant", Icon: lucide.Sparkles},
			Prompt:   func(cx *core.Scope) core.Node { return core.Text{Content: "Summarize this repo"} },
			HasFinal: func() bool { return true },
			Final:    func(cx *core.Scope) core.Node { return core.Text{Content: "Here is the architecture overview…"} },
		},
	},
	Composer: chat.Composer{
		Draft:         draft.Get,
		OnDraftChange: draft.Set,
		Placeholder:   "Ask anything…",
		OnSend:        sendPrompt,
	},
}`,
		TSXCode: `import { Conversation, Turn, Composer } from "nsgo/ui/chat"

export function Assistant() {
  const [draft, setDraft] = useState("")
  return (
    <Conversation>
      <Turn status="completed" prompt="Explain signals" final="Signals update only the nodes that read them." />
      <Composer draft={draft} onDraftChange={setDraft} onSend={handleSend} />
    </Conversation>
  )
}`,
		Features: []string{
			"完整 AI 对话轮次（Prompt、思考过程、工具调用步骤、流式最终回复）",
			"自带页内查找栏、复制/重试动作与可折叠推理块",
			"复制到项目源码后可自由改样式、布局和交互，通过 nsgo diff 跟踪上游更新",
		},
		FeatEN: []string{
			"Complete AI conversation turns with prompts, reasoning folds, tool steps, and streaming final answers",
			"Built-in find bar, turn actions, and multi-line composer with @mentions and /commands",
			"Copied directly into your repository so you own the source and track upstream via nsgo diff",
		},
	},
	"code-editor": {
		GoCode: `import uieditor "yourapp/ui/editor"

code := core.NewSignal(cx, "package main\n\nfunc main() {}\n")

uieditor.Editor{
	Value:      code.Get,
	OnChange:   code.Set,
	Language:   "go",
	FontSize:   13,
	LineHeight: 20,
	Style:      core.Style{FlexGrow: 1},
}`,
		Features: []string{
			"基于 base/editor，自动继承 NSGo UI 主题色（浅色/深色）",
			"支持多语言语法高亮、行号、折叠、多光标、诊断波浪线与 Inlay Hints",
			"支持 LSP 补全浮层与跳转定义回调",
		},
		FeatEN: []string{
			"Styled over base/editor using your active NSGo UI light/dark palette",
			"Syntax highlighting, line numbers, code folding, multi-cursor, diagnostics, and inlay hints",
			"Ready for LSP completions, hover cards, and go-to-definition",
		},
	},
	"commit-graph": {
		GoCode: `import uigraph "yourapp/ui/commitgraph"

uigraph.View{
	Commits:    func() []uigraph.Commit { return commits },
	Selection:  sel,
	OnActivate: func(c uigraph.Commit) { openCommit(c.Hash) },
	Label:      "Git History",
	Style:      core.Style{FlexGrow: 1},
}`,
		Features: []string{
			"虚拟化渲染数千条 Git 提交历史与多分支拓扑轨道",
			"支持合并节点折叠/展开、分支/Tag/HEAD 徽章与窄宽自适应",
			"键盘方向键选择与双击激活回调",
		},
		FeatEN: []string{
			"Virtualized Git commit list beside a multi-lane revision topology graph",
			"Collapsible merge nodes, HEAD/branch/remote/tag pills, and responsive narrow rows",
			"Full keyboard selection and double-click activation callbacks",
		},
	},
	"diff-view": {
		GoCode: `import uidiff "yourapp/ui/diff"

uidiff.View{
	OldValue: func() string { return before },
	NewValue: func() string { return after },
	Language: "go",
	Unified:  false, // false = side-by-side, true = unified
	Style:    core.Style{FlexGrow: 1},
}`,
		Features: []string{
			"支持并排（Side-by-side）与统一（Unified）两种代码差异视图",
			"支持词级差异高亮、语法着色与可点击展开的折叠上下文块",
			"可直接传入两个字符串或完整 git diff Patch 文本",
		},
		FeatEN: []string{
			"Side-by-side and unified diff layouts with word-level change highlights",
			"Syntax-highlighted hunks and clickable collapsed context separators",
			"Accepts either OldValue/NewValue strings or multi-file git diff patches",
		},
	},
	"file-picker": {
		GoCode: `import uifp "yourapp/ui/filepicker"

state := uifp.NewState(cx, uifp.List, false, 0)
state.Load = loadLocalFolder

uifp.Dialog{
	State:  state,
	Open:   open.Get,
	OnOpen: open.Set,
	Choose: func(path string) { openWorkspace(path) },
	Labels: uifp.Labels{Title: "Open Folder", Choose: "Open", Cancel: "Cancel"},
}`,
		Features: []string{
			"模态文件与目录选择器，内置侧边收藏栏、面包屑地址栏与图标/列表切换",
			"支持自定义异步 Load 加载器，既可浏览本地磁盘也可浏览远程 SSH/容器目录",
			"支持隐藏文件切换、排序与完整键盘导航",
		},
		FeatEN: []string{
			"Modal file and folder picker with sidebar places, breadcrumbs, and icon/list modes",
			"Pluggable async Load callback works with local disks or remote filesystems",
			"Hidden-file toggle, sorting, and full keyboard navigation",
		},
	},
	"flow-diagram": {
		GoCode: `import uiflow "yourapp/ui/flow"

uiflow.View{
	Data:      func() uiflow.Data { return graphData },
	Direction: func() uiflow.Direction { return uiflow.TopToBottom },
	Selected:  selectedID.Get,
	OnSelect:  selectedID.Set,
	Style:     core.Style{FlexGrow: 1},
}`,
		Features: []string{
			"基于 base/flow 自动分层排布有向图，内置平移与缩放相机",
			"提供 uiflow.Card 节点卡片组件，支持状态徽章、图标与高亮边框",
			"支持实线/虚线连线、边标签与节点选中环",
		},
		FeatEN: []string{
			"Automatic layered directed-graph layout with smooth pan/zoom camera",
			"Built-in uiflow.Card node surfaces with headers, icons, badges, and accent borders",
			"Solid/dashed connectors, edge labels, and focus/selection rings",
		},
	},
	"rich-editor": {
		GoCode: `import (
	"github.com/nsgo-dev/nsgo/base/richeditor"
	uirich "yourapp/ui/richeditor"
)

session, _ := richeditor.NewSession(richeditor.SessionConfig{
	Extensions: richeditor.StarterKit(richeditor.StarterOptions{}),
	Markdown:   "# Release Notes\n\nStart writing **Markdown**…",
})

uirich.View{
	Editor: session,
	Style:  core.Style{FlexGrow: 1},
}`,
		Features: []string{
			"所见即所得富文本与 Markdown 双向编辑，支持实时输入快捷语法",
			"内置标题、列表、任务清单、引用、代码块、表格与 @提及扩展",
			"按时间分组撤销/重做与原生 IME 组合输入支持",
		},
		FeatEN: []string{
			"WYSIWYG rich-text editing with live Markdown shortcuts and serialization",
			"Headings, bullet/ordered/task lists, blockquotes, code blocks, tables, and @mentions",
			"Time-grouped undo/redo history and native IME composition support",
		},
	},
	"terminal": {
		GoCode: `import (
	"github.com/nsgo-dev/nsgo/base/terminal"
	uiterm "yourapp/ui/terminal"
)

term, _ := terminal.New(terminal.Options{Cursor: terminal.CursorBlock})
cx.Cleanup(func() { term.Close() })

uiterm.View{
	Terminal: term,
	Font:     core.Font{Size: 13},
	Style:    core.Style{FlexGrow: 1},
}`,
		Features: []string{
			"基于 Ghostty 终端仿真核心，原生 GPU 渲染 256 色与 TrueColor",
			"支持本地 PTY Shell 及自定义 io.ReadWriteCloser（如 SSH 会话）",
			"内置 Ghostty 配色主题、右键菜单与触屏快捷按键栏",
		},
		FeatEN: []string{
			"Powered by Ghostty's terminal emulator with native GPU rendering and TrueColor",
			"Connects to local PTY shells or any custom io.ReadWriteCloser such as SSH",
			"Ships with built-in Ghostty themes, context menus, and touch key bars",
		},
	},

	// --- 24 Core & Ecosystem Modules ---
	"datatable": {
		GoCode: `import "github.com/nsgo-dev/nsgo/base/datatable"

datatable.DataTable{
	Columns:      func() []datatable.Column { return cols },
	RowCount:     func() int { return 1_000_000 },
	Text:         func(row, col int) string { return formatCell(row, col) },
	Stripe:       func() bool { return true },
	RowHeight:    34,
	HeaderHeight: 36,
	Style:        core.Style{FlexGrow: 1},
}`,
		TSXCode: `import { DataTable } from "nsgo/base/datatable"

export function QuotesTable() {
  return <DataTable columns={cols} rowCount={1000000} text={formatCell} stripe />
}`,
		Features: []string{
			"行列双向虚拟化，轻松流畅滚动百万行、数十列数据",
			"支持固定列（左/右）、列宽拖拽、列重排、表头分组与多选",
			"按需通过 OnVisibleRowsChange 拉取可视区数据，内存占用恒定",
		},
		FeatEN: []string{
			"Row and column virtualization handles millions of rows smoothly",
			"Pinned left/right columns, drag-to-resize, column reordering, sort headers, and selection",
			"Streams only visible rows via OnVisibleRowsChange for constant memory usage",
		},
	},
	"plot": {
		GoCode: `import "github.com/nsgo-dev/nsgo/base/plot"

plot.Plot{
	Count:  func() int { return len(months) },
	XScale: func() plot.Scale { return plot.BandScale(plot.Band{PaddingInner: 0.25}) },
	YScale: func() plot.Scale { return plot.LinearScale(0, 100) },
	Style:  core.Style{Width: core.Pct(100), Height: core.Pt(240)},
	Children: []core.Node{
		plot.Grid{Y: func() []float64 { return []float64{0, 50, 100} }},
		plot.Bar{Value: func() []float64 { return values }, Corners: plot.Corners{TopLeft: 4, TopRight: 4}},
		plot.Axis{Placement: plot.AxisBottom, Format: monthLabel},
	},
}`,
		TSXCode: `import { Plot, Bar, Axis, Grid } from "nsgo/base/plot"

export function SalesChart() {
  return (
    <Plot count={months.length} style={{ height: 240 }}>
      <Grid y={[0, 50, 100]} />
      <Bar value={values} />
      <Axis placement="bottom" />
    </Plot>
  )
}`,
		Features: []string{
			"原生 GPU 绘制折线图、面积图、柱状图、饼图、K 线、热力图与桑基图",
			"内置坐标轴、网格线、图例、悬浮十字准星与入场动效",
			"支持双 Y 轴自动对齐刻度与响应式自适应尺寸",
		},
		FeatEN: []string{
			"Native GPU-drawn line, area, bar, pie, candlestick, heatmap, and Sankey charts",
			"Built-in axes, grids, hover crosshairs, tooltips, and staggered appear animations",
			"Supports dual Y-axes with automatic tick alignment",
		},
	},
	"dock": {
		GoCode: `import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/base/dock"
)

layout := dock.Layout{
	Center: dock.Split(base.Horizontal, dock.Tabs("main.go"), dock.Tabs("Preview")),
	Left:   &dock.Region{Root: dock.Tabs("Explorer"), Size: 220},
	Bottom: &dock.Region{Root: dock.Tabs("Terminal"), Size: 160},
}

dock.Area{
	DefaultLayout: layout,
	RenderPanel:   renderWorkspacePanel,
	Style:         core.Style{FlexGrow: 1},
}`,
		TSXCode: `import { DockArea } from "nsgo/base/dock"

export function IDEWorkspace() {
  return <DockArea defaultLayout={layout} renderPanel={renderPanel} />
}`,
		Features: []string{
			"完整 IDE 级停靠工作区：中央分栏 + 左/右/底部可折叠停靠区",
			"支持标签页跨组拖拽、边缘拖出新分栏、面板最大化与尺寸拖动",
			"面板状态在跨组移动期间保持不丢失，窄屏自动切为抽屉/底部面板",
		},
		FeatEN: []string{
			"IDE-grade dockable workspace with center splits and left/right/bottom docks",
			"Drag tabs across groups or to split edges, resize handles, and zoom any pane",
			"Preserves panel state across moves and adapts into drawers on compact windows",
		},
	},
	"lucide": {
		GoCode: `import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
)

core.Icon{
	SVG:   lucide.Sparkles(),
	Style: core.Style{Width: core.Pt(18), Height: core.Pt(18), Color: core.RGB(0x2563EB)},
}`,
		TSXCode: `import { Icon } from "nsgo/core"
import { Sparkles } from "nsgo/icons/lucide"

export function BadgeIcon() {
  return <Icon svg={Sparkles} className="w-4 h-4 text-blue-600" />
}`,
		Features: []string{
			"编译期静态打包的 Lucide SVG 矢量图标集，仅链接实际用到的图标",
			"自动继承 Color 样式，支持任意尺寸无损缩放与深浅色主题切换",
		},
		FeatEN: []string{
			"Ahead-of-time compiled Lucide SVG vectors — dead-code elimination keeps binaries tiny",
			"Inherits core.Style Color for crisp light/dark theming at any DPI",
		},
	},
	"widget": {
		GoCode: `import "github.com/nsgo-dev/nsgo/widget"

func init() {
	widget.Register(widget.Kind{
		ID:     "build-status",
		Title:  "Build Status",
		Sizes:  []widget.Size{widget.Small, widget.Medium},
		Render: renderBuildWidget,
	})
}`,
		Features: []string{
			"一套 Go 代码同时输出 iOS/macOS WidgetKit 与 Android Glance 桌面小组件",
			"支持小/中/大尺寸与锁屏小组件，通过 nsgo.yaml 自动声明扩展目标",
		},
		FeatEN: []string{
			"Write home-screen and desktop widgets once in Go for WidgetKit (Apple) and Glance (Android)",
			"Supports small, medium, large, and lock-screen widget families",
		},
	},
	"mobile": {
		GoCode: `import "github.com/nsgo-dev/nsgo/mobile"

mobile.TabBar{
	Selected: tab.Get,
	OnSelect: tab.Set,
	Items: []mobile.TabItem{
		{ID: "home", Label: "Home", Icon: lucide.Home()},
		{ID: "settings", Label: "Settings", Icon: lucide.Settings()},
	},
}`,
		Features: []string{
			"iOS 与 Android 原生系统标签栏、键盘工具栏与安全区域适配",
			"在桌面端自动保持零占位，无需写平台条件分支",
		},
		FeatEN: []string{
			"Native iOS and Android system tab bars, keyboard accessory toolbars, and safe areas",
			"No-ops cleanly on desktop targets without platform build tags",
		},
	},
	"desktop": {
		GoCode: `import "github.com/nsgo-dev/nsgo/desktop"

desktop.SetTitle(cx, "NSGo Studio")
desktop.SetMenu(cx, appMenu)
desktop.RegisterShortcut(cx, "mod+shift+k", openQuickCapture)`,
		TSXCode: `import { useTitle, useGlobalShortcut } from "nsgo/desktop"

export function App() {
  useTitle("NSGo Studio")
  useGlobalShortcut("mod+shift+k", openQuickCapture)
  return <MainView />
}`,
		Features: []string{
			"原生多窗口、HUD 面板、自定义标题栏与系统菜单栏",
			"系统托盘图标与菜单、全局快捷键以及辅助功能权限引导",
		},
		FeatEN: []string{
			"Native windows, floating panels, titlebar chrome, and OS menu bars",
			"System tray menus, global hotkeys, and accessibility permission helpers",
		},
	},
	"nsgo-media": {
		GoCode: `import media "github.com/oneo-me/nsgo-media"

player, _ := media.Open(ctx, media.Source{URL: videoURL, HardwareDecode: true})
defer player.Close()

media.VideoView{
	Player: player,
	Style:  core.Style{Width: core.Pct(100), AspectRatio: 16.0 / 9.0},
}`,
		Features: []string{
			"基于 FFmpeg 的原生视频播放核心，桌面与 iOS 启用硬件解码",
			"精准音画同步、多音轨切换与 SRT/ASS 字幕渲染",
		},
		FeatEN: []string{
			"FFmpeg-backed native video player core with hardware decoding on desktop and iOS",
			"Frame-accurate audio/video sync, audio track selection, and subtitle rendering",
		},
	},
	"textview": {
		GoCode: `import (
	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/base/textview/highlight"
)

textview.TextView{
	Markdown:    markdownDoc,
	Highlighter: highlight.New(cx),
	Selectable:  true,
}`,
		TSXCode: `import { TextView } from "nsgo/base/textview"

export function DocViewer({ markdown }: { markdown: string }) {
  return <TextView markdown={markdown} selectable />
}`,
		Features: []string{
			"将 Markdown 与 HTML 原生渲染为 GPU 文本块，支持跨块选中与复制",
			"支持流式输出渐入动画（适合 AI 对话）、表格、提示框与公式/图表插件",
		},
		FeatEN: []string{
			"Renders Markdown and HTML into native GPU blocks with cross-block text selection",
			"Streaming fade-in support for AI replies, tables, GitHub alerts, math, and diagrams",
		},
	},
	"flow": {
		GoCode: `import "github.com/nsgo-dev/nsgo/base/flow"

flow.View{
	Data:      func() flow.Data { return diagram },
	Direction: func() flow.Direction { return flow.LeftToRight },
	NodeGap:   24,
	RankGap:   48,
	Style:     core.Style{FlexGrow: 1},
}`,
		TSXCode: `import { FlowView } from "nsgo/base/flow"

export function Pipeline({ data }: { data: FlowData }) {
  return <FlowView data={data} direction="left-to-right" />
}`,
		Features: []string{
			"无样式约束的底层有向图布局与连线引擎，支持自定义任意节点视图",
			"自动分层、直角折线/平滑连线与平移缩放相机集成",
		},
		FeatEN: []string{
			"Unstyled directed-graph layout engine supporting arbitrary custom node trees",
			"Automatic hierarchical ranking, orthogonal/curved connectors, and camera pan/zoom",
		},
	},
	"diagram": {
		GoCode: `import (
	"github.com/nsgo-dev/nsgo/base/diagram"
	"github.com/nsgo-dev/nsgo/base/textview"
)

textview.TextView{
	Markdown: mermaidMarkdown,
	Plugins:  []textview.Plugin{diagram.Plugin()},
}`,
		Features: []string{
			"纯 Go 原生绘制 Mermaid 图表，无需内嵌浏览器或 WebView",
			"支持流程图、时序图、类图、状态图、实体关系图与甘特图",
		},
		FeatEN: []string{
			"Pure-Go native Mermaid diagram rendering with zero browser or WebView overhead",
			"Supports flowcharts, sequence diagrams, class/state/ER diagrams, and Gantt charts",
		},
	},
	"richeditor": {
		GoCode: `import "github.com/nsgo-dev/nsgo/base/richeditor"

session, _ := richeditor.NewSession(richeditor.SessionConfig{
	Extensions: richeditor.StarterKit(richeditor.StarterOptions{}),
	Markdown:   initialMarkdown,
})

richeditor.View{Editor: session, Style: core.Style{FlexGrow: 1}}`,
		TSXCode: `import { RichEditor } from "nsgo/base/richeditor"

export function NotesEditor({ value, onChange }) {
  return <RichEditor markdown={value} onChange={onChange} />
}`,
		Features: []string{
			"可扩展的文档树编辑内核（类似 ProseMirror/TipTap），支持插件化节点与命令",
			"内置 Markdown 互转、表格编辑、选区悬浮菜单与字符统计",
		},
		FeatEN: []string{
			"Extensible document-tree editor kernel with custom node views and commands",
			"Markdown round-tripping, resizable tables, bubble menus, and character counts",
		},
	},
	"microphone": {
		GoCode: `import "github.com/nsgo-dev/nsgo/microphone"

stream, _ := microphone.Open(ctx, microphone.Config{SampleRate: 48000, Channels: 1})
defer stream.Close()
for buf := range stream.Frames() {
	processPCM(buf)
}`,
		Features: []string{
			"跨平台原生麦克风权限请求与实时 PCM 音频流采集",
			"提供音量电平回调，适合语音转写、对讲和录音应用",
		},
		FeatEN: []string{
			"Cross-platform microphone permission handling and real-time PCM audio capture",
			"Built-in level metering for voice notes, transcription, and audio tools",
		},
	},
	"toast": {
		GoCode: `import "github.com/nsgo-dev/nsgo/ui"

toaster := ui.NewToaster(cx)
toaster.Show(ui.Toast{
	Kind:        ui.ToastSuccess,
	Title:       "Build succeeded",
	Description: "NSGo App · macos_arm64",
})`,
		TSXCode: `import { useToaster } from "nsgo/ui"

const toast = useToaster()
toast.success("Build succeeded", { description: "macos_arm64" })`,
		Features: []string{
			"自动排队、定时消失、支持滑动关闭与操作按钮的轻量提示条",
			"可配置最大同时显示数量与上下左右停靠位置",
		},
		FeatEN: []string{
			"Queued auto-dismissing notifications with swipe-to-dismiss and action buttons",
			"Configurable concurrency limit and screen corner placement",
		},
	},
	"updater": {
		GoCode: `import "github.com/nsgo-dev/nsgo/updater"

// Check for Updates…: offer a newer signed release, or say the app is current
updater.Check(cx)`,
		Features: []string{
			"macOS、Windows、Linux 与 Android 内置自更新，校验签名、大小与 SHA-256",
			"直接读取 nsgo build 签名生成的 nsgo-update.yaml 更新清单",
		},
		FeatEN: []string{
			"Built-in self-updates on macOS, Windows, Linux and Android, verified by signature, size and SHA-256",
			"Reads the nsgo-update.yaml manifest that nsgo build signs",
		},
	},
	"i18n": {
		GoCode: `import "yourapp/locales"

tr := locales.For(cx)
core.Text{Content: tr.BuildSummary(targetCount, elapsedSec)}`,
		TSXCode: `import { useMessages } from "nsgo/i18n"

const t = useMessages()
return <Text>{t.buildSummary({ count: 3 })}</Text>`,
		Features: []string{
			"从 locales/*.yaml 自动生成类型安全的 Go / TSX 翻译函数",
			"完整支持 ICU MessageFormat 复数、选择与参数插值，切换语言即时刷新",
		},
		FeatEN: []string{
			"Generates type-safe Go and TSX translation accessors from locales/*.yaml",
			"Full ICU MessageFormat plurals, selects, and reactive runtime locale switching",
		},
	},
	"formula": {
		GoCode: `import (
	"github.com/nsgo-dev/nsgo/base/formula"
	"github.com/nsgo-dev/nsgo/base/textview"
)

textview.TextView{
	Markdown: "Gaussian integral: $$\\int_{-\\infty}^{\\infty} e^{-x^2}\\,dx = \\sqrt{\\pi}$$",
	Plugins:  []textview.Plugin{formula.Plugin()},
}`,
		Features: []string{
			"使用 New Computer Modern Math 字体原生排版 TeX 与 Typst 数学公式",
			"支持行内公式（$...$）与块级展示公式（$$...$$），可嵌入 TextView",
		},
		FeatEN: []string{
			"Native TeX and Typst math typesetting using New Computer Modern Math fonts",
			"Supports inline ($...$) and display ($$...$$) equations inside TextView",
		},
	},
	"tsx": {
		GoCode: `// nsgo.yaml
entry: App.tsx
tailwind:
  theme: theme.json`,
		TSXCode: `import { useState } from "nsgo/react"
import { View, Text, Button } from "nsgo/ui"

export default function App() {
  const [count, setCount] = useState(0)
  return (
    <View className="flex flex-col gap-3 p-6">
      <Text className="text-lg font-semibold">Count: {count}</Text>
      <Button onPress={() => setCount(c => c + 1)}>Increment</Button>
    </View>
  )
}`,
		Features: []string{
			"用 React 风格 TSX + Tailwind CSS 编写原生跨平台界面，无 WebView 开销",
			"支持与 Go 后端/插件混合编排，保存即热重载",
		},
		FeatEN: []string{
			"Author native GPU-rendered apps with React-style TSX and Tailwind utility classes",
			"Mixes seamlessly with Go business logic and hot-reloads on save",
		},
	},
	"editor": {
		GoCode: `import "github.com/nsgo-dev/nsgo/base/editor"

editor.Editor{
	DefaultValue: source,
	Language:     "go",
	SoftWrap:     false,
	Style:        core.Style{FlexGrow: 1},
}`,
		TSXCode: `import { Editor } from "nsgo/base/editor"

export function CodePane({ value, onChange }) {
  return <Editor language="go" value={value} onChange={onChange} />
}`,
		Features: []string{
			"高性能代码编辑器核心：语法高亮、行号、折叠、多光标、查找替换与诊断",
			"可按部位完全自定义 Styles，或直接使用 ui/editor 现成主题",
		},
		FeatEN: []string{
			"High-performance code editor kernel with folding, multi-cursor, search, and diagnostics",
			"Customizable per-part Styles or ready-to-use themed ui/editor",
		},
	},
	"diff": {
		GoCode: `import "github.com/nsgo-dev/nsgo/base/diff"

diff.DiffView{
	OldValue: func() string { return oldText },
	NewValue: func() string { return newText },
	Language: "go",
	Unified:  true,
}`,
		TSXCode: `import { DiffView } from "nsgo/base/diff"

export function PatchViewer({ patch }: { patch: string }) {
  return <DiffView patch={patch} unified />
}`,
		Features: []string{
			"无样式底层代码差异引擎，支持双栏对比、单栏统一 Diff 与多文件 Patch",
			"内置词级差异标注与折叠区块按需展开",
		},
		FeatEN: []string{
			"Headless diff view supporting split, unified, and multi-file git patches",
			"Word-level inline diff markers and expandable collapsed hunks",
		},
	},
	"commitgraph": {
		GoCode: `import "github.com/nsgo-dev/nsgo/base/commitgraph"

history := commitgraph.NewHistory(cx, commitsFn, selection)
commitgraph.Graph{History: history, Row: rowIndex}`,
		TSXCode: `import { CommitGraph } from "nsgo/base/commitgraph"

export function GitLog({ commits }) {
  return <CommitGraph commits={commits} />
}`,
		Features: []string{
			"Git DAG 轨道布局算法与原生矢量连线绘制，支持合并提交折叠",
			"可搭配任意虚拟列表自定义行内容，或直接用 ui/commitgraph",
		},
		FeatEN: []string{
			"Git DAG lane-routing algorithm and native vector connector drawing",
			"Pairs with any virtualized list or ships styled via ui/commitgraph",
		},
	},
	"highlight": {
		GoCode: `import "github.com/nsgo-dev/nsgo/base/textview/highlight"

hl := highlight.New(cx)
textview.TextView{Markdown: md, Highlighter: hl}`,
		Features: []string{
			"基于 Chroma 词法分析器，内置 250+ 种编程语言语法着色",
			"自动跟随系统浅色与深色阅读配色方案",
		},
		FeatEN: []string{
			"Chroma-powered syntax highlighting across 250+ languages",
			"Automatically follows NSGo light and dark reading palettes",
		},
	},
	"nsgotest": {
		GoCode: `import "github.com/nsgo-dev/nsgo/nsgotest"

func TestCounter(t *testing.T) {
	app := nsgotest.Start(t, CounterView, nsgotest.Size(800, 600))
	app.Press("inc-btn")
	app.Settle()
	if !app.Exists("count-1") {
		t.Fatal(app.Dump())
	}
	app.Screenshot("counter-after-click")
}`,
		Features: []string{
			"毫秒级无头 UI 测试与 macOS/iOS/Android/Web 真机/模拟器端到端测试",
			"支持模拟点击、键盘输入、断言节点树、无障碍检查与像素截图对比",
		},
		FeatEN: []string{
			"Millisecond headless UI tests plus real macOS, iOS, Android, and Web runs",
			"Simulates pointer/keyboard input, asserts element trees, and captures screenshots",
		},
	},

	// --- 24 Built-in `nsgo/ui` Components ---
	"ui-button": {
		GoCode: `import (
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

ui.Button{
	Text:    "Create Project",
	Icon:    lucide.Plus,
	Variant: ui.ButtonPrimary,
	Size:    ui.SizeDefault,
	OnPress: createProject,
}`,
		TSXCode: `import { Button, IconButton } from "nsgo/ui"

<Button variant="primary" onPress={createProject}>Create Project</Button>`,
		Features: []string{"支持 Primary、Secondary、Outline、Ghost、Tinted、Danger 六种变体", "内置三档尺寸、加载态与桌面/触屏自适应点击热区"},
		FeatEN:   []string{"Six semantic variants: Primary, Secondary, Outline, Ghost, Tinted, and Danger", "Three size presets with adaptive desktop/touch hit targets and accessibility"},
	},
	"ui-input": {
		GoCode: `import "github.com/nsgo-dev/nsgo/ui"

name := core.NewSignal(cx, "")
ui.Input{
	Value:       name.Get,
	OnChange:    name.Set,
	Placeholder: "Project name…",
	Label:       "Project Name",
}`,
		TSXCode: `import { Input } from "nsgo/ui"

<Input value={name} onChange={setName} placeholder="Project name…" />`,
		Features: []string{"支持单行/多行输入、密码掩码、错误态边框与清空按钮", "原生 IME 组合输入与全平台剪贴板快捷键"},
		FeatEN:   []string{"Single/multi-line text, password masking, validation states, and clear actions", "Native IME composition and OS clipboard shortcuts"},
	},
	"ui-select": {
		GoCode: `import "github.com/nsgo-dev/nsgo/ui"

target := core.NewSignal(cx, "macos_arm64")
ui.Select[string]{
	Value:    target.Get,
	OnChange: target.Set,
	Options: []ui.Option[string]{
		{Value: "macos_arm64", Label: "macOS (Apple Silicon)"},
		{Value: "web", Label: "WebAssembly"},
	},
}`,
		TSXCode: `import { Select, Combobox } from "nsgo/ui"

<Select value={target} onChange={setTarget} options={targets} />`,
		Features: []string{"类型安全泛型选项列表，支持搜索过滤（Combobox）与多选标签", "完整方向键导航、回车确认与 ESC 关闭"},
		FeatEN:   []string{"Type-safe generic option lists with searchable single/multi-select Combobox", "Full arrow-key navigation, typeahead, and Escape dismissal"},
	},
	"ui-command": {
		GoCode: `import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/ui"
)

ui.CommandDialog{
	Open:         open.Get,
	OnOpenChange: func(v bool, _ base.Reason) { open.Set(v) },
	Command: ui.Command{
		Items:       func() []base.CommandItem { return items },
		Placeholder: "Type a command or search…",
		OnSelect:    runCommand,
	},
}`,
		TSXCode: `import { CommandDialog } from "nsgo/ui"

<CommandDialog open={open} onOpenChange={setOpen} items={commands} onSelect={run} />`,
		Features: []string{"内置模糊搜索、命令分组、图标与快捷键角标", "支持内嵌模式（ui.Command）和全局 ⌘K 弹窗模式（ui.CommandDialog）"},
		FeatEN:   []string{"Fuzzy filtering, command grouping, icons, and keyboard shortcut hints", "Available inline via ui.Command or as a modal palette via ui.CommandDialog"},
	},
	"ui-dialog": {
		GoCode: `import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/ui"
)

ui.AlertDialog{
	Open:         open.Get,
	OnOpenChange: func(v bool, _ base.Reason) { open.Set(v) },
	Title:        "Remove SDK v0.4.0?",
	Description:  "Downloaded cache files will be removed from disk.",
	ConfirmText:  "Remove",
	Danger:       true,
	OnConfirm:    removeSDK,
}`,
		TSXCode: `import { AlertDialog } from "nsgo/ui"

<AlertDialog open={open} onOpenChange={setOpen} title="Remove SDK?" danger onConfirm={removeSDK} />`,
		Features: []string{"自动焦点陷阱、背景遮罩点击/ESC 关闭与关闭后焦点恢复", "内置危险操作确认对话框 AlertDialog"},
		FeatEN:   []string{"Automatic focus trapping, backdrop/Escape dismiss, and focus restoration", "Dedicated AlertDialog preset for destructive confirmations"},
	},
	"ui-sheet": {
		GoCode: `import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/ui"
)

ui.Sheet{
	Open:         open.Get,
	OnOpenChange: func(v bool, _ base.Reason) { open.Set(v) },
	Side:         base.SheetRight,
	Title:        "Inspector",
	Children:     []core.Node{inspectorBody},
}`,
		TSXCode: `import { Sheet } from "nsgo/ui"

<Sheet open={open} onOpenChange={setOpen} side="right" title="Inspector">
  <InspectorForm />
</Sheet>`,
		Features: []string{"支持左/右/底部滑入抽屉，弹簧过渡平滑自然", "桌面适合属性检查器，移动端自动适配底部操作表"},
		FeatEN:   []string{"Smooth spring-animated slide-over drawers from left, right, or bottom", "Ideal for desktop inspector panels and mobile bottom sheets"},
	},
	"ui-tabs": {
		GoCode: `import "github.com/nsgo-dev/nsgo/ui"

tab := core.NewSignal(cx, "overview")
ui.Tabs{
	Value:    tab.Get,
	OnChange: tab.Set,
	Items: []ui.TabItem{
		{Value: "overview", Label: "Overview"},
		{Value: "builds", Label: "Builds"},
		{Value: "settings", Label: "Settings"},
	},
}`,
		TSXCode: `import { Tabs } from "nsgo/ui"

<Tabs value={tab} onChange={setTab} items={[{ value: "overview", label: "Overview" }]} />`,
		Features: []string{"支持下划线标签、分段胶囊控件与滑动指示器动画", "支持左右方向键切换焦点与无障碍 tablist 语义"},
		FeatEN:   []string{"Underline tabs, segmented pills, and animated sliding indicators", "Arrow-key roving focus and full ARIA tablist semantics"},
	},
	"ui-accordion": {
		GoCode: `import "github.com/nsgo-dev/nsgo/ui"

openIdx := core.NewSignal(cx, 0)
ui.Accordion{
	Open:         func(i int) bool { return openIdx.Get() == i },
	OnOpenChange: func(i int, on bool) { if on { openIdx.Set(i) } else { openIdx.Set(-1) } },
	Items: []ui.AccordionItem{
		{Text: "General", Content: generalPanel},
		{Text: "Advanced", Content: advancedPanel},
	},
}`,
		TSXCode: `import { Accordion } from "nsgo/ui"

<Accordion items={sections} />`,
		Features: []string{"受控单开/多开折叠面板，展开收起带弹簧高度过渡", "另提供独立单区块 ui.Collapsible 组件"},
		FeatEN:   []string{"Controlled single or multi-open sections with spring height transitions", "Pairs with standalone ui.Collapsible disclosure containers"},
	},
	"ui-calendar": {
		GoCode: `import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/ui"
)

date := core.NewSignal(cx, base.DateValue{})
ui.Calendar{
	Value:          date.Get,
	OnChange:       date.Set,
	Range:          true,
	NumberOfMonths: 2,
}`,
		TSXCode: `import { Calendar, DatePicker } from "nsgo/ui"

<Calendar value={date} onChange={setDate} range numberOfMonths={2} />`,
		Features: []string{"支持单日、日期区间与多月并排展示，自动适配地区周起始日", "支持自定义 DisabledMatcher 禁用特定日期，可配合 DatePicker 弹窗使用"},
		FeatEN:   []string{"Single date, date range, and multi-month views with locale-aware week starts", "Custom DisabledMatcher support and popover DatePicker field"},
	},
	"ui-timefield": {
		GoCode: `import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/ui"
)

t := core.NewSignal(cx, base.TimeOfDay{Hour: 21, Minute: 30})
ui.TimeField{
	Value:    t.Get,
	OnChange: t.Set,
	Label:    "Schedule Time",
}`,
		TSXCode: `import { TimeField } from "nsgo/ui"

<TimeField value={time} onChange={setTime} label="Schedule Time" />`,
		Features: []string{"分段式时/分/秒键盘编辑，上下键步进增减", "自动遵循系统 12/24 小时制格式"},
		FeatEN:   []string{"Segmented hour/minute/second keyboard input with arrow stepping", "Automatically adapts to 12-hour or 24-hour locale formats"},
	},
	"ui-colorpicker": {
		GoCode: `import "github.com/nsgo-dev/nsgo/ui"

col := core.NewSignal(cx, core.RGB(0x2563EB))
ui.ColorPicker{
	Value:    col.Get,
	OnChange: func(c core.Color, hex string) { col.Set(c) },
}`,
		TSXCode: `import { ColorPicker } from "nsgo/ui"

<ColorPicker value={color} onChange={setColor} />`,
		Features: []string{"二维 HSB 色域拾取、色相与透明度滑块、屏幕吸管取色", "支持 HEX / RGB / HSL / OKLCH 格式切换与一键复制色值"},
		FeatEN:   []string{"2D HSB color area, hue & alpha sliders, and native screen eyedropper", "Switchable HEX, RGB, HSL, and OKLCH fields with one-click copy"},
	},
	"ui-emojipicker": {
		GoCode: `import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/ui"
)

ui.EmojiPicker{
	OnSelect: func(e base.Emoji) { insertEmoji(e.Emoji) },
}`,
		TSXCode: `import { EmojiPicker } from "nsgo/ui"

<EmojiPicker onSelect={(e) => insert(e.emoji)} />`,
		Features: []string{"完整 Unicode 表情分类、关键字搜索、肤色偏好与最近使用列表", "虚拟化网格渲染，打开即流畅滚动"},
		FeatEN:   []string{"Full categorized Unicode emoji set with search, skin tones, and recents", "Virtualized grid opens instantly without jank"},
	},
	"ui-slider": {
		GoCode: `import "github.com/nsgo-dev/nsgo/ui"

vol := core.NewSignal(cx, 68.0)
ui.Slider{Value: vol.Get, OnChange: vol.Set, Min: 0, Max: 100}
ui.NumberInput{Value: vol.Get, OnChange: vol.Set, Min: 0, Max: 100, Step: 5}`,
		TSXCode: `import { Slider, NumberInput } from "nsgo/ui"

<Slider value={vol} onChange={setVol} min={0} max={100} />`,
		Features: []string{"支持单值滑块、区间双滑块（High/OnHighChange）与垂直滑块", "搭配 NumberInput 提供精确键盘输入与步进按钮"},
		FeatEN:   []string{"Single-thumb, dual-thumb range, and vertical slider orientations", "Pairs with NumberInput for stepped numeric entry"},
	},
	"ui-controls": {
		GoCode: `import "github.com/nsgo-dev/nsgo/ui"

enabled := core.NewSignal(cx, true)
ui.Switch{Checked: enabled.Get, OnChange: enabled.Set}
ui.Checkbox{Label: "Run check before build", Checked: enabled.Get, OnChange: enabled.Set}`,
		TSXCode: `import { Switch, Checkbox, Radio } from "nsgo/ui"

<Switch checked={enabled} onChange={setEnabled} />`,
		Features: []string{"原生开关、复选框（含半选态）与单选按钮，带平滑状态过渡", "内置焦点环、空格键切换与无障碍标签关联"},
		FeatEN:   []string{"Native switches, checkboxes (with indeterminate state), and radio buttons", "Built-in focus rings, spacebar toggling, and accessible labels"},
	},
	"ui-otpinput": {
		GoCode: `import "github.com/nsgo-dev/nsgo/ui"

code := core.NewSignal(cx, "")
ui.OtpInput{
	Length:   6,
	Groups:   2,
	Value:    code.Get,
	OnChange: code.Set,
}`,
		TSXCode: `import { OtpInput } from "nsgo/ui"

<OtpInput length={6} groups={2} value={code} onChange={setCode} />`,
		Features: []string{"支持自动跳格、退格回退、剪贴板整串粘贴拆分与分组分隔", "可选 Masked 密文模式，桌面与触屏自动调整格子尺寸"},
		FeatEN:   []string{"Auto-advance, backspace retreat, full-string paste splitting, and group gaps", "Optional masked entry with adaptive desktop and touch cell sizes"},
	},
	"ui-taginput": {
		GoCode: `import "github.com/nsgo-dev/nsgo/ui"

tags := core.NewSignalFunc(cx, []string{"desktop", "metal"}, slices.Equal[[]string])
ui.TagInput{Tags: tags.Get, OnChange: tags.Set, Placeholder: "Add tag…"}
ui.Rating{Value: stars.Get, OnChange: stars.Set, Max: 5}`,
		TSXCode: `import { TagInput, Rating } from "nsgo/ui"

<TagInput tags={tags} onChange={setTags} />`,
		Features: []string{"TagInput 支持回车创建芯片标签、自定义校验 Accept 与退格删除", "Rating 支持交互式或只读星级评分与键盘步进"},
		FeatEN:   []string{"TagInput supports chip creation, custom validation via Accept, and keyboard deletion", "Rating provides interactive or readonly star scoring"},
	},
	"ui-menu": {
		GoCode: `import "github.com/nsgo-dev/nsgo/ui"

ui.Menu{
	Trigger: ui.Button{Text: "Actions", Variant: ui.ButtonSecondary},
	Items: []ui.MenuItem{
		{Text: "Duplicate", Shortcut: "mod+d", OnSelect: duplicate},
		{Text: "Delete", Danger: true, OnSelect: remove},
	},
}`,
		TSXCode: `import { Menu, ContextMenu } from "nsgo/ui"

<Menu trigger={<Button>Actions</Button>} items={menuItems} />`,
		Features: []string{"支持下拉菜单、右键 ContextMenu、嵌套子菜单、分割线与快捷键", "自动防屏幕边界裁切并支持键盘首字母检索"},
		FeatEN:   []string{"Dropdown menus, right-click ContextMenu, nested submenus, and shortcuts", "Viewport edge collision handling and keyboard typeahead"},
	},
	"ui-popover": {
		GoCode: `import "github.com/nsgo-dev/nsgo/ui"

ui.Tooltip{
	Content: "Run nsgo check",
	Trigger: ui.IconButton{Icon: lucide.Check, Label: "Check"},
}
ui.Popover{Trigger: shareBtn, Children: []core.Node{sharePanel}}`,
		TSXCode: `import { Popover, HoverCard, Tooltip } from "nsgo/ui"

<Tooltip content="Run nsgo check"><IconButton icon={Check} /></Tooltip>`,
		Features: []string{"支持 Popover 交互浮层、HoverCard 富文本预览卡与 Tooltip 提示气泡", "锚点自动翻转定位与共享悬停延迟分组"},
		FeatEN:   []string{"Interactive Popover panels, rich HoverCard previews, and delayed Tooltips", "Automatic edge-flipping placement anchored to any trigger node"},
	},
	"ui-tree": {
		GoCode: `import "github.com/nsgo-dev/nsgo/ui"

ui.Tree{
	Roots:    func() []any { return roots },
	Children: func(k any) []any { return childrenOf(k) },
	Expanded: isExpanded,
	OnExpand: setExpanded,
	Row:      renderTreeRow,
}`,
		TSXCode: `import { Tree } from "nsgo/ui"

<Tree roots={roots} childrenOf={getChildren} renderRow={renderRow} />`,
		Features: []string{"虚拟化层级树，支持万级节点流畅展开折叠", "内置键盘左右折叠/展开、多选与自定义行视图"},
		FeatEN:   []string{"Virtualized hierarchical tree supporting thousands of expandable nodes", "Arrow-key expand/collapse, selection, and custom row rendering"},
	},
	"ui-carousel": {
		GoCode: `import "github.com/nsgo-dev/nsgo/ui"

idx := core.NewSignal(cx, 0)
ui.Carousel{
	Count:      len(slides),
	Index:      idx.Get,
	OnChange:   idx.Set,
	SlideWidth: 340,
	Slide:      renderSlide,
}`,
		TSXCode: `import { Carousel } from "nsgo/ui"

<Carousel count={slides.length} index={idx} onChange={setIdx} slide={renderSlide} />`,
		Features: []string{"支持手势/滚轮横向吸附滚动、无限循环与分页指示器", "内置左右导航按钮与无障碍幻灯片播报"},
		FeatEN:   []string{"Smooth snapping horizontal scroll with optional seamless looping", "Built-in prev/next navigation and pagination indicators"},
	},
	"ui-imagecompare": {
		GoCode: `import "github.com/nsgo-dev/nsgo/ui"

pos := core.NewSignal(cx, float32(50))
ui.ImageCompare{
	Before:      beforeImg,
	After:       afterImg,
	Position:    pos.Get,
	OnChange:    pos.Set,
	BeforeLabel: "Before",
	AfterLabel:  "After",
}`,
		TSXCode: `import { ImageCompare } from "nsgo/ui"

<ImageCompare before={beforeImg} after={afterImg} beforeLabel="Before" afterLabel="After" />`,
		Features: []string{"支持鼠标拖动与键盘左右微调对比分割线", "支持横向与纵向模式，任意 core.Node 均可作为前后对比内容"},
		FeatEN:   []string{"Pointer-draggable and keyboard-adjustable before/after split divider", "Horizontal or vertical orientation accepting any core.Node on either side"},
	},
	"ui-avatar-badge": {
		GoCode: `import "github.com/nsgo-dev/nsgo/ui"

ui.Breadcrumbs{Items: []string{"Workspace", "App", "Settings"}, OnSelect: jumpTo}
ui.AvatarGroup{Members: members, Max: 4}
ui.Badge{Text: "v0.5.0"}`,
		TSXCode: `import { AvatarGroup, Badge, Breadcrumbs } from "nsgo/ui"

<AvatarGroup members={members} max={4} />`,
		Features: []string{"AvatarGroup 悬停自动展开成员头像并显示提示姓名，超出自动折叠计数", "Badge 状态标签与 Breadcrumbs 可点击路径面包屑"},
		FeatEN:   []string{"AvatarGroup spreads on hover with tooltips and collapses overflow into a count chip", "Semantic status Badges and interactive Breadcrumbs navigation"},
	},
	"ui-progress": {
		GoCode: `import "github.com/nsgo-dev/nsgo/ui"

ui.Progress{Value: pct.Get, Label: "Downloading"}
ui.ProgressRing{Value: pct.Get, Size: 48, Label: "Build"}
ui.Meter{Value: usage.Get, Variant: ui.MeterAccent}
ui.Skeleton{Lines: 3, Avatar: true}`,
		TSXCode: `import { Progress, ProgressRing, Meter, Skeleton } from "nsgo/ui"

<Progress value={pct} />`,
		Features: []string{"完整覆盖线性进度、环形进度、定量仪表条、Spinner 与骨架屏占位", "支持确定进度与不确定脉冲动画状态"},
		FeatEN:   []string{"Linear progress bars, circular rings, semantic meters, spinners, and skeletons", "Supports determinate values and indeterminate motion states"},
	},
	"ui-pagination": {
		GoCode: `import "github.com/nsgo-dev/nsgo/ui"

page := core.NewSignal(cx, 1)
ui.Pagination{Page: page.Get, TotalPages: func() int { return 12 }, OnChange: page.Set}
ui.Toolbar{Label: "Editor actions", Children: toolbarButtons}`,
		TSXCode: `import { Pagination, Toolbar } from "nsgo/ui"

<Pagination page={page} totalPages={12} onChange={setPage} />`,
		Features: []string{"Pagination 支持自动省略号折叠、紧凑模式与上一页/下一页快捷键", "Toolbar 提供无障碍工具栏容器与左右方向键漫游焦点"},
		FeatEN:   []string{"Pagination with automatic ellipsis folding and compact mobile layout", "Accessible Toolbar container with arrow-key roving focus"},
	},

	// --- 6 UI & Icon Kits (offline fallback before live GitHub README.md sync) ---
	"nsgo-ui": {
		GoCode: `import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
)

func App(cx *core.Scope) core.Node {
	return ui.Provider{
		Theme: ui.DefaultTheme(),
		Child: ui.Card{
			Title: "NSGo UI",
			Child: ui.Button{Text: "Get Started", Variant: ui.ButtonPrimary},
		},
	}
}`,
		TSXCode: `import { Provider, Card, Button } from "nsgo/ui"

export function App() {
  return (
    <Provider>
      <Card title="NSGo UI">
        <Button variant="primary">Get Started</Button>
      </Card>
    </Provider>
  )
}`,
		Features: []string{"NSGo 官方内置主题组件体系，覆盖表单、浮层、导航、数据展示与反馈全套控件", "原生支持浅色/深色系统外观与语义令牌定制"},
		FeatEN:   []string{"Official styled component kit built into NSGo covering forms, overlays, navigation, and feedback", "Native light/dark system appearance with semantic theme tokens"},
	},
	"nsgo-kubai-icons": {
		GoCode: `import (
	"github.com/nsgo-dev/nsgo/core"
	kubai "github.com/nsgo-dev/nsgo-icons-kubai"
)

core.Icon{
	SVG:   kubai.Rocket(),
	Style: core.Style{Width: core.Pt(20), Height: core.Pt(20), Color: core.RGB(0x2563EB)},
}`,
		Features: []string{"2,871 个 Kubai 矢量图标，编译期树摇按需打包", "直接返回 *core.SVG，可用于 core.Icon 和 ui.Button"},
		FeatEN:   []string{"2,871 Kubai vector icons with compile-time dead-code elimination", "Returns *core.SVG directly for core.Icon and ui.Button"},
	},
	"ai-logo": {
		GoCode: `import (
	"github.com/nsgo-dev/nsgo/core"
	ailogo "github.com/yldm-ai/ai-logo/nsgo"
)

core.Icon{
	SVG:   ailogo.MustParse("openai", ailogo.Mono),
	Style: core.Style{Width: core.Pt(24), Height: core.Pt(24)},
}`,
		Features: []string{"收录主流大模型、AI 厂商与开发工具矢量品牌 Logo", "适合 AI 客户端模型选择器、对话消息头像与供应商配置页"},
		FeatEN:   []string{"Vector brand logos for major LLM providers, AI labs, and developer tools", "Ideal for AI model pickers, agent avatars, and provider settings"},
	},
	"nsgo-iconify": {
		GoCode: `import (
	"github.com/nsgo-dev/nsgo/core"
	iconify "github.com/ayangweb/nsgo-iconify"
)

core.Icon{
	SVG:   iconify.Icon("mdi:home"),
	Style: core.Style{Width: core.Pt(20), Height: core.Pt(20)},
}`,
		Features: []string{"对接 Iconify 图标生态，在 NSGo 中统一调用多套社区图标集", "自动适配当前主题前景色与任意尺寸缩放"},
		FeatEN:   []string{"Brings the Iconify icon ecosystem into NSGo apps with a unified API", "Scales crisply at any DPI and inherits theme foreground colors"},
	},
	"workspaceui": {
		GoCode: `import (
	"github.com/nsgo-dev/nsgo/core"
	wui "github.com/frostyard/frostui"
)

// Follow repository README for workspace shell, rail, and panel primitives.`,
		Features: []string{"面向桌面专业工具的工作区 UI 套装（侧边栏、工具栏、面板与状态栏）", "适合 IDE、数据库客户端、运维控制台等生产力应用"},
		FeatEN:   []string{"Desktop workspace UI kit with rails, toolbars, panes, and status bars", "Built for IDEs, database clients, and developer productivity tools"},
	},
	"nsgo-flag-icons": {
		GoCode: `import (
	"github.com/nsgo-dev/nsgo/core"
	flags "github.com/nsgo-dev/nsgo-icons-flags"
)

core.Icon{
	SVG:   flags.CN(),
	Style: core.Style{Width: core.Pt(24), Height: core.Pt(18)},
}`,
		Features: []string{"完整 ISO 3166 国家与地区矢量国旗图标集", "适合语言切换器、国际电话区号选择与地域统计报表"},
		FeatEN:   []string{"Complete ISO 3166 vector country and region flag icon set", "Great for language switchers, phone selectors, and locale tables"},
	},
}

// componentDefaultReadme generates a clean, complete Markdown README for any NSGo component, module, UI kit, or copyable component (used immediately offline and as fallback).
func componentDefaultReadme(comp NSGoComponent, lang Language) string {
	zh := lang != LanguageEN
	var b strings.Builder

	fmt.Fprintf(&b, "# %s\n\n", comp.Name)
	if sum := comp.localizedSummary(lang); sum != "" {
		b.WriteString(sum + "\n\n")
	}

	// Installation / Import section
	if zh {
		b.WriteString("## 安装与引入\n\n")
	} else {
		b.WriteString("## Installation\n\n")
	}
	switch {
	case comp.Copyable:
		if zh {
			b.WriteString("将该组件源码复制到你的项目中，复制后完全归属你的仓库，可自由修改样式与行为：\n\n")
		} else {
			b.WriteString("Copy this component's source into your project so you own and customize it directly:\n\n")
		}
		fmt.Fprintf(&b, "```sh\ngo tool nsgo add %s\n```\n\n", comp.InstallSpec)
		if zh {
			b.WriteString("随时查看本地修改与官方上游版本的差异：\n\n")
		} else {
			b.WriteString("Inspect local edits against the upstream version at any time:\n\n")
		}
		fmt.Fprintf(&b, "```sh\ngo tool nsgo diff %s\n```\n\n", comp.InstallSpec)
	case comp.ModulePath != "":
		if zh {
			b.WriteString("通过 `nsgo add` 将该模块添加到你的项目 `go.mod`：\n\n")
		} else {
			b.WriteString("Add this module to your project's `go.mod` with `nsgo add`:\n\n")
		}
		fmt.Fprintf(&b, "```sh\ngo tool nsgo add %s\n```\n\n", comp.ModulePath)
		fmt.Fprintf(&b, "```go\nimport %q\n```\n\n", comp.ImportPath)
	default:
		if zh {
			b.WriteString("该组件已内置在 NSGo SDK 中，无需额外安装依赖，直接引入即可使用：\n\n")
		} else {
			b.WriteString("Built directly into the NSGo SDK — no extra installation required:\n\n")
		}
		if comp.ImportPath != "" {
			fmt.Fprintf(&b, "```go\nimport %q\n```\n\n", comp.ImportPath)
		}
	}

	// Quick Start & Features from spec
	if spec, ok := componentReadmeSpecs[comp.Slug]; ok {
		feats := spec.FeatEN
		if zh && len(spec.Features) > 0 {
			feats = spec.Features
		}
		if len(feats) > 0 {
			if zh {
				b.WriteString("## 核心能力\n\n")
			} else {
				b.WriteString("## Key Features\n\n")
			}
			for _, f := range feats {
				fmt.Fprintf(&b, "- %s\n", f)
			}
			b.WriteString("\n")
		}
		if spec.GoCode != "" {
			if zh {
				b.WriteString("## Go 快速上手\n\n")
			} else {
				b.WriteString("## Quick Start (Go)\n\n")
			}
			fmt.Fprintf(&b, "```go\n%s\n```\n\n", strings.TrimSpace(spec.GoCode))
		}
		if spec.TSXCode != "" {
			if zh {
				b.WriteString("## TSX 用法\n\n")
			} else {
				b.WriteString("## TSX Usage\n\n")
			}
			fmt.Fprintf(&b, "```tsx\n%s\n```\n\n", strings.TrimSpace(spec.TSXCode))
		}
	}

	// Links section
	if comp.DocsURL != "" || comp.RepoURL != "" {
		if zh {
			b.WriteString("## 相关链接\n\n")
		} else {
			b.WriteString("## Links\n\n")
		}
		if comp.DocsURL != "" {
			fmt.Fprintf(&b, "- %s: %s\n", func() string {
				if zh {
					return "官方文档"
				}
				return "Documentation"
			}(), comp.DocsURL)
		}
		if comp.RepoURL != "" {
			fmt.Fprintf(&b, "- %s: %s\n", func() string {
				if zh {
					return "源码仓库"
				}
				return "Repository"
			}(), comp.RepoURL)
		}
	}

	return strings.TrimSpace(b.String()) + "\n"
}

// stripYAMLFrontmatter removes leading --- ... --- YAML frontmatter from Markdown docs.
func stripYAMLFrontmatter(md string) string {
	s := strings.TrimPrefix(md, "\uFEFF")
	if !strings.HasPrefix(s, "---\n") && !strings.HasPrefix(s, "---\r\n") {
		return md
	}
	rest := s[4:]
	idx := strings.Index(rest, "\n---")
	if idx < 0 {
		return md
	}
	after := rest[idx+4:]
	after = strings.TrimLeft(after, "\r\n")
	return after
}

var (
	reMDLink     = regexp.MustCompile(`!?\[([^\]]*)\]\([^)]+\)`)
	reHTMLTag    = regexp.MustCompile(`<[^>]+>`)
	reInlineBold = regexp.MustCompile(`\*\*([^*]+)\*\*`)
	reInlineCode = regexp.MustCompile("`([^`]+)`")
)

func cleanInlineMarkdown(s string) string {
	s = reMDLink.ReplaceAllString(s, "$1")
	s = reHTMLTag.ReplaceAllString(s, "")
	s = reInlineBold.ReplaceAllString(s, "$1")
	s = reInlineCode.ReplaceAllString(s, "$1")
	return strings.TrimSpace(s)
}

type mdBlockKind uint8

const (
	mdHeading mdBlockKind = iota
	mdParagraph
	mdCode
	mdList
	mdQuote
	mdTable
	mdRule
)

type mdBlock struct {
	Kind  mdBlockKind
	Level int
	Lang  string
	Text  string
	Items []string
	Rows  [][]string
}

// parseMarkdownBlocks parses a README Markdown document into structured blocks for native rendering.
func parseMarkdownBlocks(raw string) []mdBlock {
	src := strings.ReplaceAll(stripYAMLFrontmatter(raw), "\r\n", "\n")
	lines := strings.Split(src, "\n")
	var out []mdBlock

	for i := 0; i < len(lines); {
		line := lines[i]
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			i++
			continue
		}
		// Skip standalone HTML block lines (GitHub README centered badge/logo divs).
		if strings.HasPrefix(trimmed, "<") && strings.HasSuffix(trimmed, ">") && !strings.Contains(trimmed, "://") {
			i++
			continue
		}
		// Fenced code block
		if strings.HasPrefix(trimmed, "```") {
			lang := strings.TrimSpace(strings.TrimPrefix(trimmed, "```"))
			i++
			var codeLines []string
			for i < len(lines) && !strings.HasPrefix(strings.TrimSpace(lines[i]), "```") {
				codeLines = append(codeLines, lines[i])
				i++
			}
			if i < len(lines) {
				i++
			}
			out = append(out, mdBlock{Kind: mdCode, Lang: lang, Text: strings.Join(codeLines, "\n")})
			continue
		}
		// Horizontal rule
		if trimmed == "---" || trimmed == "***" || trimmed == "___" {
			out = append(out, mdBlock{Kind: mdRule})
			i++
			continue
		}
		// Headings
		if strings.HasPrefix(trimmed, "#") {
			lvl := 0
			for lvl < len(trimmed) && trimmed[lvl] == '#' {
				lvl++
			}
			if lvl <= 4 && lvl < len(trimmed) && trimmed[lvl] == ' ' {
				txt := cleanInlineMarkdown(trimmed[lvl+1:])
				if txt != "" {
					out = append(out, mdBlock{Kind: mdHeading, Level: lvl, Text: txt})
				}
				i++
				continue
			}
		}
		// Blockquote
		if strings.HasPrefix(trimmed, ">") {
			var qLines []string
			for i < len(lines) && strings.HasPrefix(strings.TrimSpace(lines[i]), ">") {
				q := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(lines[i]), ">"))
				if q != "" && !strings.HasPrefix(q, "[!") {
					qLines = append(qLines, cleanInlineMarkdown(q))
				}
				i++
			}
			if len(qLines) > 0 {
				out = append(out, mdBlock{Kind: mdQuote, Text: strings.Join(qLines, " ")})
			}
			continue
		}
		// Markdown table
		if strings.HasPrefix(trimmed, "|") && i+1 < len(lines) && strings.Contains(lines[i+1], "---") {
			var rows [][]string
			for i < len(lines) && strings.HasPrefix(strings.TrimSpace(lines[i]), "|") {
				r := strings.Trim(strings.TrimSpace(lines[i]), "|")
				cells := strings.Split(r, "|")
				isSep := true
				cleaned := make([]string, 0, len(cells))
				for _, cell := range cells {
					c := strings.TrimSpace(cell)
					if strings.Trim(c, "-: ") != "" {
						isSep = false
					}
					cleaned = append(cleaned, cleanInlineMarkdown(c))
				}
				if !isSep {
					rows = append(rows, cleaned)
				}
				i++
			}
			if len(rows) > 0 {
				out = append(out, mdBlock{Kind: mdTable, Rows: rows})
			}
			continue
		}
		// Unordered / ordered list
		if strings.HasPrefix(trimmed, "- ") || strings.HasPrefix(trimmed, "* ") {
			var items []string
			for i < len(lines) {
				t := strings.TrimSpace(lines[i])
				if strings.HasPrefix(t, "- ") || strings.HasPrefix(t, "* ") {
					txt := cleanInlineMarkdown(t[2:])
					if txt != "" {
						items = append(items, txt)
					}
					i++
				} else {
					break
				}
			}
			if len(items) > 0 {
				out = append(out, mdBlock{Kind: mdList, Items: items})
			}
			continue
		}
		// Paragraph
		var pLines []string
		for i < len(lines) {
			t := strings.TrimSpace(lines[i])
			if t == "" || strings.HasPrefix(t, "#") || strings.HasPrefix(t, "```") || strings.HasPrefix(t, "- ") || strings.HasPrefix(t, "* ") || strings.HasPrefix(t, ">") || strings.HasPrefix(t, "|") || t == "---" {
				break
			}
			if cleaned := cleanInlineMarkdown(t); cleaned != "" {
				pLines = append(pLines, cleaned)
			}
			i++
		}
		if len(pLines) > 0 {
			out = append(out, mdBlock{Kind: mdParagraph, Text: strings.Join(pLines, " ")})
		}
	}
	return out
}
