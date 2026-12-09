package launcher

import (
	"fmt"
	"runtime"
	"slices"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

func settingsView(l *Launcher) core.Node {
	isAppMode := l.Mode() == ModeApp
	sec := l.SettingsSection()
	if isAppMode && (sec == "kiln" || sec == "download") {
		sec = "general"
	}
	cfg := l.Config()
	engines := l.Engines()

	var sections [][2]string
	if isAppMode {
		sections = [][2]string{
			{"general", l.tr("通用", "General")},
			{"engine", "NSGo SDK"},
			{"build", l.tr("构建", "Build")},
			{"plugins", l.tr("插件", "Plugins")},
			{"account", l.tr("账户", "Account")},
			{"about", l.tr("关于", "About")},
		}
	} else {
		sections = [][2]string{
			{"general", l.tr("通用", "General")},
			{"engine", l.tr("引擎与 SDK", "Engine & SDK")},
			{"build", l.tr("构建", "Build")},
			{"kiln", l.tr("建模", "Modeling")},
			{"plugins", l.tr("插件", "Plugins")},
			{"download", l.tr("下载与存储", "Downloads & Storage")},
			{"account", l.tr("账户", "Account")},
			{"about", l.tr("关于", "About")},
		}
	}
	navItems := []core.Node{
		studioBtn("settings-back", l.tr("返回", "Back to ")+l.viewTitle(l.PrevView()), lucide.ChevronLeft, colClear, colSecondary, colClear, 32, 6, 13, 500, func() {
			l.LeaveSettings()
		}),
		core.Text{Content: l.tr("设置", "Settings"), Style: core.Style{FontSize: 22, FontWeight: 600, Color: colText, Margin: core.Edges{Top: 6, Bottom: 10}}},
	}
	for _, s := range sections {
		id, lbl := s[0], s[1]
		navItems = append(navItems, navItemBtn("settings-sec-"+id, lbl, nil, sec == id, 32, func() {
			l.SetSettingsSection(id)
		}))
	}

	var pane core.Node
	switch sec {
	case "engine":
		chanEngines := filterEnginesByChannel(engines, cfg.UpdateChannel)
		engOpts := make([]ui.Option[string], 0, len(chanEngines)+1)
		hasSelected := false
		for _, e := range chanEngines {
			if e.ID == cfg.DefaultEngine {
				hasSelected = true
			}
			engOpts = append(engOpts, ui.Option[string]{Value: e.ID, Label: "NSGo " + shortEngineVersion(e.Version) + "（" + e.Channel + "）"})
		}
		if !hasSelected {
			for _, e := range engines {
				if e.ID == cfg.DefaultEngine {
					engOpts = append([]ui.Option[string]{{Value: e.ID, Label: "NSGo " + shortEngineVersion(e.Version) + "（" + e.Channel + "）"}}, engOpts...)
					break
				}
			}
		}
		subDescs := map[ReleaseChannel]string{
			ChannelStable:  l.tr("只提醒正式版", "Stable releases only"),
			ChannelRC:      l.tr("提醒正式版和发布候选", "Stable and release candidates"),
			ChannelBeta:    l.tr("提醒正式版、RC 和测试版", "Stable, RC, and beta builds"),
			ChannelNightly: l.tr("每天的夜间构建都会提醒", "Daily nightly builds"),
		}
		chOpts := []ui.Option[ReleaseChannel]{
			{Value: ChannelStable, Label: l.tr("Stable · 正式版", "Stable")},
			{Value: ChannelRC, Label: l.tr("RC · 发布候选", "RC")},
			{Value: ChannelBeta, Label: l.tr("Beta · 测试版", "Beta")},
			{Value: ChannelNightly, Label: l.tr("Nightly · 每日构建", "Nightly")},
		}
		engCardTitle := l.tr("引擎与 SDK", "Engine & SDK")
		if isAppMode {
			engCardTitle = "NSGo SDK"
		}
		pane = settingsSectionCard(engCardTitle,
			settingsRow(l.tr("新项目默认引擎", "Default engine for new projects"), l.tr("已有项目继续使用各自 go.mod 里锁定的版本", "Existing projects keep their go.mod version"),
				ui.Select[string]{
					TestID:   "settings-default-engine",
					Value:    func() string { return cfg.DefaultEngine },
					Options:  engOpts,
					OnChange: func(v string) { l.SetDefaultEngine(v) },
					Style:    core.Style{Width: core.Pt(240), Height: core.Pt(32), Background: colField, BorderColor: colFieldRim, CornerRadius: 6},
				}),
			settingsRow(l.tr("更新渠道", "Update channel"), subDescs[cfg.UpdateChannel],
				ui.Select[ReleaseChannel]{
					TestID:   "settings-update-channel",
					Value:    func() ReleaseChannel { return cfg.UpdateChannel },
					Options:  chOpts,
					OnChange: func(ch ReleaseChannel) { l.SetUpdateChannel(ch) },
					Style:    core.Style{Width: core.Pt(240), Height: core.Pt(32), Background: colField, BorderColor: colFieldRim, CornerRadius: 6},
				}),
			settingsRow(l.tr("自动安装引擎更新", "Auto-install engine updates"), l.tr("只在没有项目正在构建时安装，不会改动项目锁定的版本", "Installs when idle without changing locked project versions"),
				ui.Switch{TestID: "settings-sw-autoupdate", Checked: func() bool { return cfg.AutoUpdateEngine }, OnChange: func(bool) { l.ToggleSettingSwitch("autoupdate") }}),
			settingsRow(l.tr("安装位置", "Install directory"), cfg.EngineDir+" · "+l.tr("已用 ", "Used ")+l.EngineUsedSizeLabel(),
				secondaryBtn("settings-eng-dir", l.tr("选择目录", "Browse"), nil, 32, func() { l.PickEngineDir() })),
		)

	case "build":
		targetChips := make([]core.Node, 0, len(AllPlatforms))
		for _, p := range AllPlatforms {
			pl := p
			on := slices.Contains(cfg.DefaultTargets, pl.ID)
			bg, fg, rim := colClear, colSecondary, colFieldRim
			if on {
				bg = core.RGBA(0x2563EB, 0.14)
				fg = colText
				rim = core.RGBA(0x2563EB, 0.55)
			}
			targetChips = append(targetChips, studioBtn("settings-target-"+string(pl.ID), pl.Name, nil, bg, fg, rim, 28, 10, 12, 500, func() {
				l.ToggleDefaultTarget(pl.ID)
			}))
		}
		pane = settingsSectionCard(l.tr("构建", "Build"),
			settingsRow(l.tr("默认构建目标", "Default build targets"), l.tr("新建项目时预先勾选", "Preselected when creating new projects"),
				core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 6}, Children: targetChips}),
			settingsRow(l.tr("并行构建任务", "Parallel build jobs"), "",
				ui.Select[string]{
					TestID: "settings-jobs",
					Value:  func() string { return cfg.ParallelJobs },
					Options: []ui.Option[string]{
						{Value: "auto", Label: fmt.Sprintf(l.tr("自动（%d 核）", "Auto (%d cores)"), runtime.NumCPU())},
						{Value: "8", Label: "8"},
						{Value: "4", Label: "4"},
						{Value: "2", Label: "2"},
					},
					OnChange: func(v string) { l.SetSettingOption("parallelJobs", v) },
					Style:    core.Style{Width: core.Pt(160), Height: core.Pt(32), Background: colField, BorderColor: colFieldRim, CornerRadius: 6},
				}),
			settingsRow(l.tr("构建前运行 go vet", "Run check before build"), l.tr("发现问题时停止构建并在日志里列出", "Stops the build and lists problems in the log"),
				ui.Switch{TestID: "settings-sw-vet", Checked: func() bool { return cfg.VetBeforeBuild }, OnChange: func(bool) { l.ToggleSettingSwitch("vet") }}),
			settingsRow(l.tr("构建完成时通知", "Notify when build finishes"), "",
				ui.Switch{TestID: "settings-sw-notify", Checked: func() bool { return cfg.NotifyOnBuild }, OnChange: func(bool) { l.ToggleSettingSwitch("notify") }}),
		)

	case "kiln":
		pane = settingsSectionCard(l.tr("建模（Kiln）", "Modeling (Kiln)"),
			settingsRow(l.tr("预览渲染尺寸", "Preview render size"), l.tr("视口里点「渲染」时的输出尺寸", "Output dimensions when rendering in viewport"),
				ui.Select[string]{
					TestID: "settings-ksize",
					Value:  func() string { return cfg.KilnPreviewSize },
					Options: []ui.Option[string]{
						{Value: "960x540", Label: "960×540"},
						{Value: "1280x720", Label: "1280×720"},
						{Value: "1920x1080", Label: "1920×1080"},
					},
					OnChange: func(v string) { l.SetSettingOption("kilnPreviewSize", v) },
					Style:    core.Style{Width: core.Pt(150), Height: core.Pt(32), Background: colField, BorderColor: colFieldRim, CornerRadius: 6},
				}),
			settingsRow(l.tr("抗锯齿", "Antialiasing"), "",
				ui.Select[string]{
					TestID: "settings-msaa",
					Value:  func() string { return cfg.KilnAntialias },
					Options: []ui.Option[string]{
						{Value: "MSAA 4", Label: "MSAA 4"},
						{Value: "MSAA 2", Label: "MSAA 2"},
						{Value: "FXAA", Label: "FXAA"},
						{Value: "off", Label: l.tr("关闭", "Off")},
					},
					OnChange: func(v string) { l.SetSettingOption("kilnAntialias", v) },
					Style:    core.Style{Width: core.Pt(150), Height: core.Pt(32), Background: colField, BorderColor: colFieldRim, CornerRadius: 6},
				}),
			settingsRow(l.tr("打开场景时自动运行 kiln check", "Auto-run kiln check on open"), l.tr("在右侧「检查」里列出单位、悬空零件、IK 够不到等问题", "Reports scale, floating parts, and IK reach issues in Check"),
				ui.Switch{TestID: "settings-sw-kcheck", Checked: func() bool { return cfg.KilnAutoCheck }, OnChange: func(bool) { l.ToggleSettingSwitch("kcheck") }}),
		)

	case "download":
		cacheBtn := l.tr("清理缓存", "Clear Cache")
		if l.CacheSizeLabel() == "0 B" {
			cacheBtn = l.tr("已清理", "Cleared")
		}
		pane = settingsSectionCard(l.tr("下载与存储", "Downloads & Storage"),
			settingsRow(l.tr("下载限速", "Bandwidth limit"), "",
				ui.Select[string]{
					TestID: "settings-bw",
					Value:  func() string { return cfg.BandwidthLimit },
					Options: []ui.Option[string]{
						{Value: "unlimited", Label: l.tr("不限速", "Unlimited")},
						{Value: "10 MB/s", Label: "10 MB/s"},
						{Value: "5 MB/s", Label: "5 MB/s"},
						{Value: "1 MB/s", Label: "1 MB/s"},
					},
					OnChange: func(v string) { l.SetSettingOption("bandwidthLimit", v) },
					Style:    core.Style{Width: core.Pt(150), Height: core.Pt(32), Background: colField, BorderColor: colFieldRim, CornerRadius: 6},
				}),
			settingsRow(l.tr("下载缓存", "Download cache"), l.CacheLocationLabel()+" · "+l.CacheSizeLabel(),
				secondaryBtn("settings-clear-cache", cacheBtn, nil, 32, func() { l.ClearCache() })),
			settingsRow(l.tr("游戏安装位置", "Games install directory"), cfg.GamesDir+" · "+l.tr("已用 ", "Used ")+l.GamesUsedSizeLabel(),
				secondaryBtn("settings-games-dir", l.tr("选择目录", "Browse"), nil, 32, func() { l.PickGamesDir() })),
		)

	case "account":
		initial := profileInitial(cfg.ProfileName)
		signBtn := l.tr("退出登录", "Sign Out")
		if !l.SignedIn() {
			signBtn = l.tr("登录", "Sign In")
		}
		wizBtn := l.tr("连接", "Connect")
		if cfg.WizConnected {
			wizBtn = l.tr("断开", "Disconnect")
		}
		ghUser := l.GitHubUser()
		ghDesc := l.tr("未检测到本机 gh CLI 登录（终端运行 gh auth login 可关联）", "No local gh CLI login detected (run `gh auth login` to link)")
		ghBadge := l.tr("未连接", "Not linked")
		ghBadgeCol := colMuted
		if ghUser != "" {
			ghDesc = l.tr("已通过本机 GitHub CLI 识别账号 @", "Authenticated via local GitHub CLI as @") + ghUser
			ghBadge = "@" + ghUser
			ghBadgeCol = colLive
		}
		wizDesc := l.tr("wiz.games · 云服务尚未接入，当前仅支持本地构建发布", "wiz.games · Cloud publishing not yet configured; local release builds supported")
		if l.IsSeeded() {
			wizDesc = l.tr("wiz.games · 连接后可以在发布时直接上架", "wiz.games · Publish directly when connected")
		}
		accountRows := []core.Node{
			core.View{
				Style: core.Style{
					Direction:      core.Row,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifySpaceBetween,
					Padding:        core.Symmetric(14, 16),
					Borders:        core.Edges{Bottom: 1},
					BorderColor:    colRowBorder,
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10},
						Children: []core.Node{
							core.View{
								Style: core.Style{Width: core.Pt(32), Height: core.Pt(32), CornerRadius: 16, Background: colAvatarBg, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
								Children: []core.Node{
									core.Text{Content: initial, Style: core.Style{FontSize: 13, FontWeight: 600, Color: colText}},
								},
							},
							core.View{
								Style: core.Style{Gap: 1},
								Children: []core.Node{
									core.Text{Content: l.profileDisplayName(cfg.ProfileName), Style: core.Style{FontSize: 14, Color: colText}},
									core.Text{Content: cfg.ProfileEmail, Style: core.Style{FontSize: 12, Color: colMuted}},
								},
							},
						},
					},
					secondaryBtn("settings-sign-toggle", signBtn, nil, 32, func() { l.ToggleSignIn() }),
				},
			},
			settingsRow("GitHub", ghDesc,
				core.Text{Content: ghBadge, Style: core.Style{FontSize: 13, Color: ghBadgeCol}}),
		}
		if !isAppMode {
			accountRows = append(accountRows, settingsRow("Wiz Games", wizDesc, func() core.Node {
				if !l.IsSeeded() {
					return badgePill(l.tr("即将推出", "Coming Soon"), colField, colMuted, false)
				}
				return secondaryBtn("settings-wiz-btn", wizBtn, nil, 32, func() { l.ToggleWizConnect() })
			}()))
		}
		pane = settingsSectionCard(l.tr("账户", "Account"), accountRows...)

	case "plugins":
		dir := cfg.PluginsDir
		if dir == "" {
			dir = "~/sdk/nsgo/plugins"
		}
		pluginRows := []core.Node{
			settingsRow(l.tr("本地插件目录", "Local plugins directory"), l.tr("启动时扫描包含 launcher-plugin.yaml 或 plugin.yaml 的子目录", "Scanned on startup for launcher-plugin.yaml or plugin.yaml subdirectories"),
				core.View{
					Style: core.Style{Width: core.Pt(260)},
					Children: []core.Node{
						textInputField("settings-plugins-dir", func() string { return dir }, "~/sdk/nsgo/plugins", true, func(v string) {
							l.SetPluginsDir(v)
						}),
					},
				}),
		}
		if !isAppMode {
			pluginRows = append(pluginRows, settingsRow(l.tr("插件市场索引源", "Marketplace index sources"), fmt.Sprintf("%s %d %s", l.tr("官方共享库 +", "Official library +"), len(cfg.LibrarySources), l.tr("个自定义索引源", "custom sources")),
				secondaryBtn("settings-open-marketplace", l.tr("管理索引源", "Manage Sources"), nil, 32, func() {
					l.SetPluginsTab("marketplace")
					if !l.Marketplace().SourcesOpen {
						l.ToggleMarketplaceSources()
					}
					l.Navigate(ViewPlugins)
				})))
		}
		pluginRows = append(pluginRows, settingsRow(l.tr("插件管理与扩展", "Manage plugins & extensions"), fmt.Sprintf("%s %d %s", l.tr("当前已注册", "Currently registered"), len(l.Plugins()), l.tr("个插件", "plugins")),
			secondaryBtn("settings-open-plugins", l.tr("打开插件中心", "Open Plugins"), nil, 32, func() { l.Navigate(ViewPlugins) })))
		pane = settingsSectionCard(l.tr("插件", "Plugins"), pluginRows...)

	case "about":
		updBtn := l.tr("检查更新", "Check for Updates")
		switch l.UpdateCheckStatus() {
		case "busy":
			updBtn = l.tr("检查中...", "Checking...")
		case "done":
			updBtn = l.tr("重新检查", "Recheck")
		}
		aboutSub := l.tr("默认引擎 NSGo ", "Default engine NSGo ") + shortEngineVersion(l.DefaultEngineVersion())
		if latest := l.LatestGameVersion(); latest != "" {
			aboutSub += " · " + l.tr("最新 NSGo Game ", "Latest NSGo Game ") + latest
		}
		pane = settingsSectionCard(l.tr("关于", "About"),
			settingsRow(l.tr("NSGo 启动器", "NSGo Launcher"), aboutSub,
				secondaryBtn("settings-check-upd", updBtn, nil, 32, func() { l.CheckLauncherUpdate() })),
			settingsRow(l.tr("文档与反馈", "Docs & Feedback"), "github.com/nsgo-dev/nsgo-game",
				secondaryBtn("settings-open-docs", l.tr("打开文档", "Open Docs"), nil, 32, func() { l.Navigate(ViewDocs) })),
		)

	default:
		curTheme := cfg.Theme.Effective()
		themeSpecs := []struct {
			id  ThemeMode
			lbl string
		}{
			{ThemeLight, l.tr("浅色", "Light")},
			{ThemeDark, l.tr("深色", "Dark")},
			{ThemeSystem, l.tr("跟随系统", "System")},
		}
		themeBtns := make([]core.Node, 0, len(themeSpecs))
		for _, ts := range themeSpecs {
			t := ts
			on := curTheme == t.id
			bg, fg := colClear, colSecondary
			if on {
				bg, fg = colTabActive, colActiveText
			}
			themeBtns = append(themeBtns, studioBtn("settings-theme-"+string(t.id), t.lbl, nil, bg, fg, colClear, 26, 12, 12, 500, func() {
				l.SetTheme(t.id)
			}))
		}
		pane = settingsSectionCard(l.tr("通用", "General"),
			settingsRow(l.tr("外观主题", "Appearance"), l.tr("切换深色、浅色或跟随系统外观", "Switch between light, dark, or system appearance"),
				core.View{
					Style:    core.Style{Direction: core.Row, Gap: 2, Padding: core.All(3), Background: colBg, BorderWidth: 1, BorderColor: colFieldRim, CornerRadius: 6},
					Children: themeBtns,
				}),
			settingsRow(l.tr("语言", "Language"), "",
				ui.Select[Language]{
					TestID: "settings-lang",
					Value:  func() Language { return cfg.Language },
					Options: []ui.Option[Language]{
						{Value: LanguageZH, Label: "简体中文"},
						{Value: LanguageZHTW, Label: "繁體中文"},
						{Value: LanguageEN, Label: "English"},
						{Value: LanguageJA, Label: "日本語"},
					},
					OnChange: func(v Language) { l.SetLanguage(v) },
					Style:    core.Style{Width: core.Pt(160), Height: core.Pt(32), Background: colField, BorderColor: colFieldRim, CornerRadius: 6},
				}),
			settingsRow(l.tr("启动时打开", "Open on startup"), "",
				ui.Select[string]{
					TestID: "settings-start-page",
					Value:  func() string { return cfg.StartPage },
					Options: func() []ui.Option[string] {
						if isAppMode {
							return []ui.Option[string]{
								{Value: "home", Label: l.tr("应用工作台", "Apps Workspace")},
								{Value: "last", Label: l.tr("上次关闭时的页面", "Last visited page")},
							}
						}
						return []ui.Option[string]{
							{Value: "home", Label: l.tr("工作台", "Workspace")},
							{Value: "last", Label: l.tr("上次关闭时的页面", "Last visited page")},
							{Value: "library", Label: l.tr("游戏库", "Library")},
						}
					}(),
					OnChange: func(v string) { l.SetSettingOption("startPage", v) },
					Style:    core.Style{Width: core.Pt(180), Height: core.Pt(32), Background: colField, BorderColor: colFieldRim, CornerRadius: 6},
				}),
			settingsRow(l.tr("开机自动启动", "Launch at login"), l.tr("登录系统后在后台启动，并检查引擎更新", "Starts in background and checks for engine updates"),
				ui.Switch{TestID: "settings-sw-autostart", Checked: func() bool { return cfg.AutoStart }, OnChange: func(bool) { l.ToggleSettingSwitch("autostart") }}),
			settingsRow(l.tr("关闭窗口时最小化到托盘", "Minimize to tray on close"), l.tr("下载和构建会在后台继续", "Downloads and builds continue in the background"),
				ui.Switch{TestID: "settings-sw-tray", Checked: func() bool { return cfg.MinimizeToTray }, OnChange: func(bool) { l.ToggleSettingSwitch("tray") }}),
		)
	}

	return core.View{
		TestID: "view-settings",
		Style:  core.Style{Direction: core.Row, AlignItems: core.AlignStart, Gap: 32},
		Children: []core.Node{
			core.View{Style: core.Style{Width: core.Pt(170), FlexShrink: core.Shrink(0), Gap: 2}, Children: navItems},
			core.View{Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: 24}, Children: []core.Node{pane}},
		},
	}
}

func settingsSectionCard(title string, rows ...core.Node) core.Node {
	return core.View{
		Style: core.Style{Gap: 10},
		Children: []core.Node{
			core.Text{Content: title, Style: core.Style{FontSize: 18, FontWeight: 600, Color: colText}},
			cardBox(rows...),
		},
	}
}

func settingsRow(title, desc string, control core.Node) core.Node {
	left := []core.Node{
		core.Text{Content: title, Style: core.Style{FontSize: 14, Color: colText}},
	}
	if desc != "" {
		left = append(left, core.Text{Content: desc, Style: core.Style{FontSize: 12, Color: colMuted}})
	}
	return core.View{
		Style: core.Style{
			Direction:      core.Row,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifySpaceBetween,
			Padding:        core.Symmetric(14, 16),
			Gap:            24,
			Borders:        core.Edges{Bottom: 1},
			BorderColor:    colRowBorder,
			Transition:     trRow,
			Hover:          rowHoverStyle(),
		},
		Children: []core.Node{
			core.View{Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: 2}, Children: left},
			control,
		},
	}
}
