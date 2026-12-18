package launcher

import (
	"os"
	"path/filepath"
	"strings"
)

func defaultProjects() []Project {
	return []Project{
		{
			ID:          "orbit",
			Name:        "星环学院",
			Repo:        "orbit-academy-game",
			Path:        "~/code/orbit-academy-game",
			Engine:      "v0.5.1-nightly.20261204",
			SDK:         "Game v0.4.0-rc.3",
			Version:     "0.6.0",
			UpgradeKind: "nightly",
			BuildStatus: BuildOK,
			BuildText:   "Web · 已部署",
			BuildWhen:   "3 天前 · orbit-academy.nsgo.games",
			AccentColor: 0x3B82F6,
			Pinned:      true,
			Targets: []TargetBuildState{
				{Target: TargetWeb, Status: BuildOK, Detail: "12月5日 14:20 · 已部署到 orbit-academy.nsgo.games"},
				{Target: TargetWindows, Status: BuildNone, Detail: "还没有构建过"},
				{Target: TargetMacOS, Status: BuildNone, Detail: "还没有构建过"},
			},
			History: []BuildRecord{
				{ProjectID: "orbit", Project: "星环学院", Repo: "orbit-academy-game", Target: TargetWeb, OK: true, At: "12月5日 14:20", Message: "部署到 orbit-academy.nsgo.games"},
				{ProjectID: "orbit", Project: "星环学院", Repo: "orbit-academy-game", Target: TargetWeb, OK: true, At: "12月1日 09:12"},
			},
			Compatibility: map[string]CompatLevel{
				"v0.5.0":                  CompatOK,
				"v0.5.1-nightly.20261207": CompatCurrent,
				"v0.4.0":                  CompatTooOld,
				"v0.4.1-nightly.20261202": CompatTooOld,
				"v0.3.4":                  CompatTooOld,
				"main@93838ce":            CompatOK,
			},
		},
		{
			ID:          "sandial",
			Name:        "沙晷",
			Repo:        "game-sandial",
			Path:        "~/code/game-sandial",
			Engine:      "v0.4.1-nightly.20261202",
			SDK:         "Game v0.3.1",
			Version:     "0.3.0",
			UpgradeKind: "ok",
			BuildStatus: BuildOK,
			BuildText:   "Windows · 构建成功",
			BuildWhen:   "4 天前",
			AccentColor: 0xD99B52,
			Pinned:      true,
			Targets: []TargetBuildState{
				{Target: TargetWindows, Status: BuildOK, Detail: "12月4日 18:42 · dist/windows_x64/Sandial.exe"},
				{Target: TargetMacOS, Status: BuildOK, Detail: "12月2日 10:08"},
				{Target: TargetLinux, Status: BuildNone, Detail: "还没有构建过"},
			},
			History: []BuildRecord{
				{ProjectID: "sandial", Project: "沙晷", Repo: "game-sandial", Target: TargetWindows, OK: true, At: "12月4日 18:42", Message: "214 个资源文件"},
				{ProjectID: "sandial", Project: "沙晷", Repo: "game-sandial", Target: TargetMacOS, OK: true, At: "12月2日 10:08"},
			},
			Compatibility: map[string]CompatLevel{
				"v0.5.0":                  CompatOK,
				"v0.5.1-nightly.20261207": CompatRisk2,
				"v0.4.0":                  CompatCurrent,
				"v0.3.4":                  CompatTooOld,
			},
		},
		{
			ID:          "ember",
			Name:        "余烬守望",
			Repo:        "game-ember-vigil",
			Path:        "~/code/game-ember-vigil",
			Engine:      "v0.3.4",
			SDK:         "Game v0.3.0",
			Version:     "1.0.1",
			UpgradeKind: "risk",
			BuildStatus: BuildFailed,
			BuildText:   "macOS · 构建失败",
			BuildWhen:   "8 天前 · 查看日志",
			AccentColor: 0xE05A47,
			Targets: []TargetBuildState{
				{Target: TargetMacOS, Status: BuildFailed, Detail: "11月30日 21:15 · go.mod 要求 nsgo v0.3.4"},
				{Target: TargetWindows, Status: BuildOK, Detail: "11月26日 16:51"},
				{Target: TargetLinux, Status: BuildNone, Detail: "还没有构建过"},
			},
			History: []BuildRecord{
				{ProjectID: "ember", Project: "余烬守望", Repo: "game-ember-vigil", Target: TargetMacOS, OK: false, At: "11月30日 21:15", Message: "go.mod 要求 nsgo v0.3.4，当时默认引擎是 v0.5.0"},
				{ProjectID: "ember", Project: "余烬守望", Repo: "game-ember-vigil", Target: TargetWindows, OK: true, At: "11月26日 16:51"},
			},
			Compatibility: map[string]CompatLevel{
				"v0.5.0":                  CompatRisk4,
				"v0.5.1-nightly.20261207": CompatRisk4,
				"v0.4.0":                  CompatOK,
				"v0.4.1-nightly.20261202": CompatRisk2,
				"v0.3.4":                  CompatCurrent,
				"main@93838ce":            CompatRisk4,
			},
		},
		{
			ID:          "nsgo-notes",
			Kind:        ProjectKindApp,
			AppID:       "dev.nsgo.notes",
			Name:        "NSGo Notes",
			Repo:        "nsgo-notes",
			Path:        "~/code/nsgo-notes",
			Engine:      "v0.5.0",
			SDK:         "NSGo App",
			Version:     "0.4.0",
			DevTarget:   "native",
			UpgradeKind: "none",
			BuildStatus: BuildOK,
			BuildText:   "macOS · 构建成功",
			BuildWhen:   "昨天 · NSGo App",
			AccentColor: 0x10B981,
			Targets: []TargetBuildState{
				{Target: TargetMacOS, Status: BuildOK, Detail: "昨天 16:10 · dist/macos_arm64/NSGo Notes.app"},
				{Target: TargetWeb, Status: BuildOK, Detail: "3 天前 · dist/web/"},
				{Target: TargetIOS, Status: BuildNone, Detail: "还没有构建过"},
				{Target: TargetAndroid, Status: BuildNone, Detail: "还没有构建过"},
			},
			History: []BuildRecord{
				{ProjectID: "nsgo-notes", Project: "NSGo Notes", Repo: "nsgo-notes", Target: TargetMacOS, OK: true, At: "昨天 16:10", Message: "nsgo.yaml · dev.nsgo.notes"},
			},
			Compatibility: map[string]CompatLevel{
				"v0.5.0":                  CompatCurrent,
				"v0.5.1-nightly.20261207": CompatOK,
				"v0.4.0":                  CompatOK,
				"v0.3.4":                  CompatTooOld,
			},
		},
		{
			ID:          "termdesk",
			Kind:        ProjectKindApp,
			AppID:       "dev.nsgo.termdesk",
			Name:        "TermDesk",
			Repo:        "termdesk",
			Path:        "~/code/termdesk",
			Engine:      "v0.5.1-nightly.20261207",
			SDK:         "NSGo App",
			Version:     "0.2.1",
			DevTarget:   "native",
			UpgradeKind: "nightly",
			BuildStatus: BuildOK,
			BuildText:   "Linux · 构建成功",
			BuildWhen:   "2 天前 · NSGo App",
			AccentColor: 0x06B6D4,
			Targets: []TargetBuildState{
				{Target: TargetMacOS, Status: BuildOK, Detail: "2 天前 · dist/macos_arm64/TermDesk.app"},
				{Target: TargetWindows, Status: BuildNone, Detail: "还没有构建过"},
				{Target: TargetLinux, Status: BuildOK, Detail: "2 天前 · dist/linux_x64/termdesk"},
			},
			History: []BuildRecord{
				{ProjectID: "termdesk", Project: "TermDesk", Repo: "termdesk", Target: TargetLinux, OK: true, At: "2 天前 11:30", Message: "nsgo.yaml · dev.nsgo.termdesk"},
			},
			Compatibility: map[string]CompatLevel{
				"v0.5.0":                  CompatOK,
				"v0.5.1-nightly.20261207": CompatCurrent,
				"v0.4.0":                  CompatTooOld,
				"v0.3.4":                  CompatTooOld,
			},
		},
	}
}

func defaultInstalledEngines() []EngineInstall {
	return []EngineInstall{
		{ID: "v0.5.0", Channel: "Stable", Version: "v0.5.0", Path: "~/sdk/nsgo/v0.5.0"},
		{ID: "n1207", Channel: "Nightly", Version: "v0.5.1-nightly.20261207", Path: "~/sdk/nsgo/nightly"},
		{ID: "n1202", Channel: "Nightly", Version: "v0.4.1-nightly.20261202", Path: "~/sdk/nsgo/v0.4.1-nightly.20261202"},
		{ID: "v0.3.4", Channel: "Stable", Version: "v0.3.4", Path: "~/sdk/nsgo/v0.3.4"},
	}
}

func defaultAvailableReleases() map[ReleaseChannel][]AvailableRelease {
	return map[ReleaseChannel][]AvailableRelease{
		ChannelStable: {
			{Component: "NSGo", Version: "v0.5.0", Channel: ChannelStable, Note: "已安装 · 默认"},
			{Component: "NSGo Game", Version: "v0.3.0", Channel: ChannelStable, Note: "沙晷、余烬守望在用"},
			{Component: "NSGo", Version: "v0.4.0", Channel: ChannelStable, Note: ""},
			{Component: "NSGo", Version: "v0.3.4", Channel: ChannelStable, Note: "已安装"},
		},
		ChannelRC: {
			{Component: "NSGo Game", Version: "v0.4.0-rc.3", Channel: ChannelRC, Note: "星环学院在用 · 12 月 4 日"},
			{Component: "NSGo Game", Version: "v0.4.0-rc.2", Channel: ChannelRC, Note: ""},
			{Component: "NSGo Game", Version: "v0.4.0-rc.1", Channel: ChannelRC, Note: ""},
			{Component: "NSGo Game", Version: "v0.3.0-rc.1", Channel: ChannelRC, Note: "已发布为 v0.3.0"},
		},
		ChannelBeta: {},
		ChannelNightly: {
			{Component: "NSGo", Version: "v0.5.1-nightly.20261207", Channel: ChannelNightly, Note: "已安装"},
			{Component: "NSGo", Version: "v0.5.1-nightly.20261206", Channel: ChannelNightly, Note: ""},
			{Component: "NSGo", Version: "v0.5.1-nightly.20261205", Channel: ChannelNightly, Note: ""},
			{Component: "NSGo", Version: "v0.5.1-nightly.20261204", Channel: ChannelNightly, Note: ""},
		},
	}
}

func defaultDemos() []Demo {
	return []Demo{
		{
			ID:          "caverun",
			Title:       "Cave Run",
			Category:    "2D",
			Description: "横版平台跳跃：穿过三间洞穴、收集宝石、躲开岩浆，带触屏方向键。",
			Packages:    "tilemap · sprite · input",
			TemplateID:  "platformer2d",
			Segments:    []string{"加载 Tiled 地图", "角色移动与跳跃", "触屏方向键", "萤火虫压力测试"},
			SourceFile:  "examples/caverun/assets.go:176",
			SourceCode: `func (a *gameAssets) loadLevelMap() (*tilemap.Tilemap, error) {
	return tilemap.LoadTiled(a.levelJSON, tilemap.TilesetLoader{
		LoadImage: func(imagePath string) (core.ImageSource, error) {
			if path.Base(imagePath) == "tileset.png" {
				return a.tilesetImg, nil
			}
			return core.ImageSource{URI: imagePath}, nil
		},
	})
}`,
			AccentColor: 0xE67E22,
		},
		{
			ID:          "cryptquest",
			Title:       "CryptQuest",
			Category:    "2D",
			Description: "俯视角地牢冒险，骷髅守卫用 A* 绕墙追人，六个平台都能构建。",
			Packages:    "pathfind · flow · tilemap",
			TemplateID:  "roguelike2d",
			Segments:    []string{"A* 寻路", "巡逻状态机", "视线检测", "全平台构建"},
			SourceFile:  "examples/cryptquest/game.go:730",
			SourceCode: `func (g *Game) planEnemyPath(e *Enemy, goal pathfind.Cell) bool {
	ep := e.Center()
	start := g.World.CellAt(float32(ep.X), float32(ep.Y))
	path, _, ok := g.astar.FindInto(e.Path, g.World.Nav, start, goal)
	if !ok {
		e.Path = e.Path[:0]
		return false
	}
	e.Path = path
	e.SmoothPath = pathfind.SmoothGridPathInto(e.SmoothPath, g.World.Nav, e.Path, enemyPathOptions)
	return true
}`,
			AccentColor: 0x8B5CF6,
		},
		{
			ID:          "starburst",
			Title:       "Starburst",
			Category:    "2D",
			Description: "双摇杆竞技场射击，一个 sprite.Batch 画 1000 多个精灵和子弹。",
			Packages:    "sprite · particles · physics",
			TemplateID:  "survivors2d",
			Segments:    []string{"单批次绘制", "子弹与粒子", "确定性模拟", "程序化像素图"},
			SourceFile:  "examples/starburst/arena.go:277",
			SourceCode: `a.batch = sprite.Batch{
	Atlas:   atlas,
	Sprites: make([]*sprite.Sprite, 0, maxBatchSprites),
}
a.Camera = tilemap.Camera{
	X:         ArenaWidth * 0.5,
	Y:         ArenaHeight * 0.5,
	Zoom:      1,
	Width:     VirtualWidth,
	Height:    VirtualHeight,
	ShakeSeed: seed ^ 0x51A4E,
}`,
			AccentColor: 0x06B6D4,
		},
		{
			ID:          "slidegem",
			Title:       "SlideGem",
			Category:    "2D",
			Description: "6×6 滑动三消，关卡写在 level.yaml 里，不依赖任何外部素材。",
			Packages:    "match3 · random",
			TemplateID:  "match3",
			Segments:    []string{"读取关卡", "固定种子开局", "消除与掉落", "触屏手势"},
			SourceFile:  "examples/slidegem/board.go:100",
			SourceCode: `inner, err := match3.NewBoard(lvl, random.New(seed))
if err != nil {
	panic("slidegem: new board: " + err.Error())
}
return &Board{
	Seed:  seed,
	Inner: inner,
}`,
			AccentColor: 0xEC4899,
		},
		{
			ID:          "lantern3d",
			Title:       "Lantern 3D",
			Category:    "3D",
			Description: "2D 与 3D 场景互相切换，3D 关卡从场景文件和 glTF 模型生成。",
			Packages:    "scene3d · gltf · scenemodel",
			TemplateID:  "action3d",
			Segments:    []string{"场景文件", "glTF 模型", "轨道相机", "2D ↔ 3D 切换"},
			SourceFile:  "examples/lantern3d/scene.go:44",
			SourceCode: `type Scene struct {
	// World holds the level's node tree, and Level the geometry
	// and materials scenemodel.Build attached to its nodes.
	World *scene3d.Scene
	Level *scenemodel.Built
	Model *gltf.Document

	Camera     *scene3d.Camera
	PrevCamera scene3d.Camera
}`,
			AccentColor: 0xF59E0B,
		},
		{
			ID:          "showcase3d",
			Title:       "Showcase 3D",
			Category:    "3D",
			Description: "用 Kenney 的 CC0 模型搭出的小镇广场：骑士在黄昏里走动，太阳落下，灯笼亮起，萤火虫飞出来。",
			Packages:    "scenemodel · anim3d · render3d · particles",
			TemplateID:  "action3d",
			Segments:    []string{"glTF 角色动画", "物理天空与时间", "阴影与雾", "GPU 粒子", "演示模式"},
			SourceFile:  "examples/showcase3d/town.go:379",
			SourceCode: `func (t *town) setHour(hour float64) {
	d := daylightAt(t.Hour)
	t.sun.Node.SetRotation(math3d.LookRotation(d.KeyDirection, up))
	t.sun.Doc.Color = hexColor(d.KeyColor)
	t.sun.Doc.Intensity = &key

	env := &t.Level.Environment
	env.Ambient = d.Ambient
	env.IBLIntensity = d.IBL
	t.applyFlicker()
}`,
			AccentColor: 0xFB923C,
		},
		{
			ID:          "fountain",
			Title:       "Fountain",
			Category:    "性能",
			Description: "四个粒子喷泉同时保持 5000 个粒子，用来测设备帧率。",
			Packages:    "particles · game",
			TemplateID:  "starter",
			Segments:    []string{"粒子发射器", "固定步长循环", "帧率监视"},
			SourceFile:  "examples/fountain/scene.go:62",
			SourceCode: `s.Emitters = append(s.Emitters, &particles.Emitter{
	Atlas:       atlas,
	Frames:      []sprite.Frame{atlas.Frames[glows[i]], atlas.Frames["spark"]},
	X:           float32(VirtualWidth) * float32(2*i+1) / (2 * fountainCount),
	Y:           VirtualHeight - 40,
	Shape:       particles.Circle(6),
	LifetimeMin: 1200 * time.Millisecond,
	LifetimeMax: 2200 * time.Millisecond,
})`,
			AccentColor: 0x38BDF8,
		},
	}
}

// DefaultTemplates returns the built-in catalog of all 27 NSGo Game project templates.
func DefaultTemplates() []Template {
	return []Template{
		{ID: "starter", Name: "起始项目", TitleEN: "Starter", Tags: "默认", TagsEN: "Default", Category: "starter", Description: "一个动画精灵、点击计分和测试，new 不带 -template 时用的就是它。", SummaryEN: "An animated sprite, tap scoring, and tests.", Default: true},
		{ID: "platformer2d", Name: "平台跳跃", TitleEN: "Platformer 2D", Tags: "2D", Category: "2d", Description: "提灯人跑跳穿过 Lantern Hills 的三个房间，收集火花，点亮的灯就是复活点。", SummaryEN: "Run and jump across three Lantern Hills rooms with lamp checkpoints.", Reference: "Lantern Hills", DemoID: "caverun"},
		{ID: "metroidvania2d", Name: "银河恶魔城", TitleEN: "Metroidvania 2D", Tags: "2D", Category: "2d", Description: "两个区域十二个房间，能力门、二段跳、冲刺、存档点和世界地图。", SummaryEN: "Two biomes, twelve rooms, ability gates, double jump, dash, and world map.", Reference: "Mossy Hollow"},
		{ID: "roguelike2d", Name: "回合制肉鸽", TitleEN: "Roguelike 2D", Tags: "2D", Category: "2d", Description: "深入 Glimmerdeep 五层地牢，打怪，收集武器、护甲和药剂。", SummaryEN: "Five dungeon floors with turn-based combat and gear.", Reference: "Glimmerdeep", DemoID: "cryptquest"},
		{ID: "survivors2d", Name: "类幸存者", TitleEN: "Survivors 2D", Tags: "2D · 移动", TagsEN: "2D · Mobile", Category: "mobile", Description: "一关十分钟，英雄只管走位，三把武器自动开火，同屏 1500 个敌人。", SummaryEN: "Ten-minute auto-firing horde survival with 1500 enemies.", DemoID: "starburst"},
		{ID: "shmup2d", Name: "竖版弹幕射击", TitleEN: "Shmup 2D", Tags: "2D · 竖屏", TagsEN: "2D · Portrait", Category: "mobile", Description: "270×480 竖屏战场，敌机按俯冲、蛇行、交叉等轨迹成波入场。", SummaryEN: "Portrait 270x480 bullet-hell waves."},
		{ID: "match3", Name: "三消", TitleEN: "Match-3", Tags: "2D · 移动", TagsEN: "2D · Mobile", Category: "mobile", Description: "两组共二十关，步数目标、特殊宝石、障碍、三星评价和恢复体力。", SummaryEN: "Twenty match-3 stages with specials, blockers, and star ratings.", Reference: "Gem Garden", DemoID: "slidegem"},
		{ID: "merge2d", Name: "合成", TitleEN: "Merge 2D", Tags: "2D · 竖屏", TagsEN: "2D · Portrait", Category: "mobile", Description: "7×9 竖屏棋盘，三条八级合成链，生成器消耗会自动恢复的体力。", SummaryEN: "7x9 merge board with three 8-tier chains and energy.", Reference: "Market Garden"},
		{ID: "puzzle2d", Name: "滑动解谜", TitleEN: "Puzzle 2D", Tags: "2D", Category: "2d", Description: "火花一直滑到撞墙才停，沿途点亮灯；步数内点亮所有灯过关。", SummaryEN: "Slide a spark to light every lamp within par moves."},
		{ID: "physics2d", Name: "物理解谜", TitleEN: "Physics 2D", Tags: "2D", Category: "2d", Description: "拉弹弓打塌木、石、玻璃堆，打断绳索和铰链，清空整个场地。", SummaryEN: "Slingshot physics stacks, ropes, and breakable hinges.", Reference: "Topple Yard"},
		{ID: "towerdefense2d", Name: "塔防", TitleEN: "Tower Defense 2D", Tags: "2D", Category: "2d", Description: "敌人沿路走向城门，在路边草地建塔、升级，守住 Bramble Gate。", SummaryEN: "Build and upgrade roadside towers to defend Bramble Gate.", Reference: "Bramble Gate"},
		{ID: "rts2d", Name: "即时战略", TitleEN: "RTS 2D", Tags: "2D", Category: "2d", Description: "采水晶、造兵营、三种兵种、战争迷雾、框选编队和电脑对手。", SummaryEN: "Harvest crystals, train units, fog of war, box select, and AI.", Reference: "Shardfront"},
		{ID: "rpg2d", Name: "俯视角 RPG", TitleEN: "Top-Down RPG 2D", Tags: "2D", Category: "2d", Description: "小镇和城外草地、三个可对话角色、背包装备、一个任务、回合制战斗。", SummaryEN: "Town, dialogue NPCs, inventory, quest, and turn-based battles.", Reference: "Hollowbrook"},
		{ID: "farm2d", Name: "农场模拟", TitleEN: "Farm Sim 2D", Tags: "2D", Category: "2d", Description: "耕地、播种、浇水、睡觉结束一天，每浇一天水作物长一阶。", SummaryEN: "Till, plant, water, and sleep through crop growth stages.", Reference: "Thistle Acre"},
		{ID: "fighting2d", Name: "格斗", TitleEN: "Fighting 2D", Tags: "2D", Category: "2d", Description: "两名原创角色，搓招必杀、取消连段、上下段防御，三局两胜。", SummaryEN: "Motion inputs, cancel combos, high/low guard, best of three."},
		{ID: "versus2d", Name: "联网对战", TitleEN: "Versus 2D", Tags: "2D · 联网", TagsEN: "2D · Online", Category: "net", Description: "1v1 回滚网络同步，确定性整数模拟，房间码和邀请链接。", SummaryEN: "1v1 rollback netcode with deterministic simulation and room codes."},
		{ID: "coop2d", Name: "联网合作", TitleEN: "Co-op 2D", Tags: "2D · 联网", TagsEN: "2D · Online", Category: "net", Description: "1 到 4 人房间，服务器权威固定帧，每个玩家各自的视角。", SummaryEN: "1-4 player server-authoritative co-op rooms."},
		{ID: "league2d", Name: "排行榜街机", TitleEN: "League Arcade 2D", Tags: "2D · 联网", TagsEN: "2D · Online", Category: "net", Description: "竖屏 60 秒一局，本地最高分加总榜、周榜两个在线排行榜。", SummaryEN: "60-second portrait arcade with all-time and weekly leaderboards.", Reference: "Score League"},
		{ID: "cards2d", Name: "卡牌", TitleEN: "Cards 2D", Tags: "2D", Category: "2d", Description: "原创单人纸牌，五张手牌，每种花色的梯子从 1 爬到 9。", SummaryEN: "Original solitaire card game climbing ladders from 1 to 9.", Reference: "Suit Ladders"},
		{ID: "idle", Name: "放置", TitleEN: "Idle", Tags: "2D · 移动", TagsEN: "2D · Mobile", Category: "mobile", Description: "守住一堆火，用余烬买发生器和升级，离线也有收益，可以转生。", SummaryEN: "Tend the hearth with generators, offline progress, and prestige.", Reference: "Hearthkeeper"},
		{ID: "rhythm", Name: "节奏", TitleEN: "Rhythm", Tags: "2D", Category: "2d", Description: "音符沿四条轨道随节拍落下，命中攒连击和能量，失误扣能量。", SummaryEN: "Four-lane beat map with combos and audio latency calibration."},
		{ID: "tap2d", Name: "单指无尽", TitleEN: "One-Tap Endless 2D", Tags: "2D · 小游戏", TagsEN: "2D · Mini Game", Category: "mobile", Description: "竖屏一指操作换道躲障碍，适合手机、网页和小游戏平台。", SummaryEN: "Portrait one-tap lane switcher for mobile and mini games."},
		{ID: "visualnovel", Name: "视觉小说", TitleEN: "Visual Novel", Tags: "2D", Category: "2d", Description: "制图师要在天亮前带着地图渡过雾河，三次选择决定船夫是否信任她。", SummaryEN: "Branching Yarn Spinner narrative across the misty river.", Reference: "Lantern Crossing"},
		{ID: "shell2d", Name: "应用内的游戏", TitleEN: "In-App Game 2D", Tags: "2D · 原生 UI", TagsEN: "2D · Native UI", Category: "2d", Description: "首页、设置、统计都是 NSGo 原生页面，游戏只是其中一页。", SummaryEN: "Native NSGo app shell with an embedded playable game view.", Reference: "Comet Catch"},
		{ID: "action3d", Name: "3D 动作冒险", TitleEN: "Action 3D", Tags: "3D", Category: "3d", Description: "骑士穿过庭院打倒守卫，跳上高台拿钥匙，打开通往神殿的门。", SummaryEN: "3D knight courtyard action adventure with glTF models.", DemoID: "lantern3d"},
		{ID: "fps3d", Name: "第一人称射击", TitleEN: "FPS 3D", Tags: "3D", Category: "3d", Description: "用步枪和发射器守住场地，扛过三波无人机和守卫。", SummaryEN: "First-person arena defense against three waves.", Reference: "Relay Yard"},
		{ID: "racing3d", Name: "3D 赛车", TitleEN: "Racing 3D", Tags: "3D", Category: "3d", Description: "封闭赛道两圈，从最后发车对抗两名电脑车手，带最佳圈幽灵车。", SummaryEN: "Two-lap circuit race with AI rivals and lap ghosts."},
	}
}

// DefaultAppTemplates returns the official NSGo App starter templates used by `nsgo init`.
func DefaultAppTemplates() []Template {
	return []Template{
		{ID: "nsgo-go", Kind: ProjectKindApp, InitTemplate: "go", Name: "空白 NSGo 应用", TitleEN: "Blank NSGo App", Tags: "Go · 默认", TagsEN: "Go · Default", Category: "go", Description: "最小原生 NSGo 桌面/移动/Web 应用骨架：nsgo.yaml、main.go 与 nsgotest 测试。", SummaryEN: "Minimal native NSGo app scaffold with nsgo.yaml, main.go, and nsgotest.", Default: true},
		{ID: "nsgo-desktop", Kind: ProjectKindApp, InitTemplate: "desktop", Name: "桌面工作台应用", TitleEN: "Desktop Workspace App", Tags: "Go · 桌面", TagsEN: "Go · Desktop", Category: "desktop", Description: "带原生菜单栏、可折叠侧栏、工具栏与快捷键的跨平台桌面应用模板。", SummaryEN: "Cross-platform desktop shell with native menu bar, sidebar, toolbar, and shortcuts."},
		{ID: "nsgo-notes", Kind: ProjectKindApp, InitTemplate: "notes", Name: "笔记与文档应用", TitleEN: "Notes App", Tags: "Go · 桌面", TagsEN: "Go · Desktop", Category: "desktop", Description: "双栏笔记列表、富文本/Markdown 编辑区与本地持久化存储。", SummaryEN: "Split-pane notes list, editor, search, and local persistence."},
		{ID: "nsgo-tabs", Kind: ProjectKindApp, InitTemplate: "tabs", Name: "多标签移动与桌面应用", TitleEN: "Tabbed Navigation App", Tags: "Go · 跨端", TagsEN: "Go · Cross-Platform", Category: "go", Description: "桌面侧栏与移动端底部标签栏自适应导航结构。", SummaryEN: "Adaptive navigation shell with desktop sidebar and mobile tab bar."},
		{ID: "nsgo-fetch", Kind: ProjectKindApp, InitTemplate: "fetch", Name: "网络请求与数据看板", TitleEN: "HTTP Fetch & Data App", Tags: "Go · 网络", TagsEN: "Go · Network", Category: "go", Description: "演示异步 HTTP 拉取、加载/错误态与响应式 Signal 列表刷新。", SummaryEN: "Async HTTP fetching, loading/error states, and reactive Signal updates."},
		{ID: "nsgo-server-todolist", Kind: ProjectKindApp, InitTemplate: "server-todolist", Name: "Go 全栈待办应用", TitleEN: "Go Full-Stack Todo App", Tags: "Go · 全栈", TagsEN: "Go · Full-Stack", Category: "fullstack", Description: "同一 Go 仓库内包含服务端 API 与 NSGo 多端原生客户端的待办应用。", SummaryEN: "Go backend API paired with a native NSGo client in one module."},
		{ID: "nsgo-tsx", Kind: ProjectKindApp, InitTemplate: "github.com/nsgo-dev/nsgo-tsx#tsx", Name: "TSX 起步应用", TitleEN: "NSGo TSX Starter", Tags: "TSX · Tailwind", Category: "tsx", Description: "使用 TypeScript + JSX 与 Tailwind 类名编写界面，热重载且零 Node 运行时。", SummaryEN: "Starter TSX app styled with Tailwind classes, hot reload, and built-in tests."},
		{ID: "nsgo-tsx-mixed", Kind: ProjectKindApp, InitTemplate: "github.com/nsgo-dev/nsgo-tsx#mixed", Name: "Go + TSX 混合应用", TitleEN: "Go + TSX Mixed App", Tags: "TSX · Go 混编", TagsEN: "TSX · Go Mixed", Category: "tsx", Description: "在 TSX 界面中直接导入原生 Go 组件、函数与类型，兼顾开发效率与系统能力。", SummaryEN: "Hybrid app whose TSX UI directly imports native Go components, functions, and classes."},
		{ID: "nsgo-tsx-notes", Kind: ProjectKindApp, InitTemplate: "github.com/nsgo-dev/nsgo-tsx#notes", Name: "TSX 离线笔记应用", TitleEN: "TSX Offline Notes App", Tags: "TSX · 跨端", TagsEN: "TSX · Cross-Platform", Category: "tsx", Description: "基于导航栈与设备本地存储的 TSX 离线笔记应用，支持多端原生渲染。", SummaryEN: "Offline TSX notes app on a navigation stack with local on-device storage."},
		{ID: "nsgo-tsx-server-todolist", Kind: ProjectKindApp, InitTemplate: "github.com/nsgo-dev/nsgo-tsx#server-todolist", Name: "TSX 全栈待办应用", TitleEN: "TSX Full-Stack Todo App", Tags: "TSX · 全栈", TagsEN: "TSX · Full-Stack", Category: "fullstack", Description: "TSX 多端原生客户端配 gin + GORM + Postgres/SQLite 后端服务与 Docker 配置。", SummaryEN: "TSX native client paired with a gin, GORM, and Postgres/SQLite server with Docker."},
		{ID: "nsgo-tsx-plugin", Kind: ProjectKindApp, InitTemplate: "github.com/nsgo-dev/nsgo-tsx#plugin", Name: "TSX 沙盒插件包", TitleEN: "Signed TSX Plugin", Tags: "TSX · 插件", TagsEN: "TSX · Plugin", Category: "tsx", Description: "可签名的 TSX 插件包模板，声明 capabilities 权限边界与默认资源限制。", SummaryEN: "Signed TSX plugin package declaring capabilities and default sandbox limits."},
	}
}

func defaultDocArticles() []DocArticle {
	return []DocArticle{
		{ID: "快速开始", Group: "入门", Title: "快速开始", File: "getting-started.md", Intro: "创建一个 NSGo 游戏，在桌面、Web、iOS 和 Android 上运行它：在固定步长的循环里画一个动画精灵，处理触摸和鼠标输入，再播放声音。", CodeLabel: "终端", Code: "go run github.com/nsgo-dev/nsgo-game/cmd/game@latest new mygame\ncd mygame\ngo tool nsgo dev"},
		{ID: "命令行", Group: "入门", Title: "命令行", File: "cli.md", Intro: "game 是游戏层的命令行工具：打包精灵图集、转换音频、生成资源清单、编码纹理、打开场景编辑器、构建发布包、无头回放输入录制、对比基准测试，以及新建项目。", CodeLabel: "终端", Code: "go run github.com/nsgo-dev/nsgo-game/cmd/game@latest new mygame\ngo tool game check\ngo tool game generate"},
		{ID: "项目文件 game.yaml", Group: "入门", Title: "项目文件 game.yaml", File: "project.md", Intro: "game.yaml 是游戏根目录下唯一的设置文件：名称、id 和版本，窗口和虚拟分辨率，输入映射，音频总线，启动时加载的场景和资源，各平台的导出预设，以及启用的 Go 插件。", CodeLabel: "game.yaml", Code: "version: 2\nname: Cave Run"},
		{ID: "从 Unity 迁移", Group: "迁移", Title: "从 Unity 迁移", File: "from-unity.md", Intro: "把 Unity 的场景、GameObject 和组件、资源、事件、Input System、物理和构建，对应到这一层的写法。这里的游戏是 NSGo 组件里的 Go 代码，场景、预制体和设置都是带版本号的 YAML 文本，对象 ID 可读且跨保存不变，改动在 diff 里一目了然。"},
		{ID: "从 Godot 迁移", Group: "迁移", Title: "从 Godot 迁移", File: "from-godot.md", Intro: "把 Godot 4 的场景、节点、资源、信号、输入映射、物理和导出对应过来。最大的变化是游戏写在哪：这里是 NSGo 组件里的 Go 代码，场景和设置是手写或从编辑器保存的 YAML 文本。"},
		{ID: "从 GameMaker 迁移", Group: "迁移", Title: "从 GameMaker 迁移", File: "from-gamemaker.md", Intro: "把 GameMaker 的房间、对象、事件、精灵、序列和导出对应过来。房间变成 YAML 场景文件，每一步运行的代码是固定步长循环上的系统，而不是每个对象的 Step 事件。"},
		{ID: "游戏循环", Group: "核心", Title: "游戏循环", File: "loop.md", Intro: "gameloop.Loop 在 NSGo 的显示帧上驱动固定步长更新和插值绘制，应用切到后台时自动暂停。这样跳跃高度和碰撞不会随着 60 Hz、120 Hz 等不同刷新率而改变。", CodeLabel: "Go", Code: `import "github.com/nsgo-dev/nsgo-game/pkg/gameloop"`},
		{ID: "实体与调度", Group: "核心", Title: "实体与调度", File: "entities.md", Intro: "一个零反射的小型 ECS：带代际的实体、类型化的稀疏集组件、无分配查询、按拓扑排序的系统、预制体，以及和 game/save 集成的 JSON 世界快照。", CodeLabel: "Go", Code: `import "github.com/nsgo-dev/nsgo-game/pkg/entities"`},
		{ID: "输入", Group: "核心", Title: "输入", File: "input.md", Intro: "Actions 把键盘、手柄、触摸映射成游戏里的动作。所有 Actions 方法都在引擎的 goroutine 上运行，和 core.View 回调、gameloop.Loop.Update 在同一个线程。", CodeLabel: "Go", Code: `import "github.com/nsgo-dev/nsgo-game/pkg/input"`},
		{ID: "流程与状态机", Group: "核心", Title: "流程与状态机", File: "flow.md", Intro: "flow 不读系统时钟、不开 goroutine、不持有包级状态：每个原语都跟着你的循环暂停，可以确定性回放，并且按场景干净隔离。", CodeLabel: "Go", Code: `import "github.com/nsgo-dev/nsgo-game/pkg/flow"`},
		{ID: "精灵与图集", Group: "功能", Title: "精灵与图集", File: "sprite.md", Intro: "Atlas 把一张打包好的图片和它的命名帧、可选的命名动画放在一起；sprite.Batch 用一次绘制画出成百上千个精灵。", CodeLabel: "Go", Code: `import "github.com/nsgo-dev/nsgo-game/pkg/sprite"`},
		{ID: "瓦片地图", Group: "功能", Title: "瓦片地图", File: "tilemap.md", Intro: "绘制正交、等距、交错和六边形瓦片世界，带视锥剔除；加载 Tiled 的 .tmx/.tmj 地图和 YAML 图块集；查询碰撞标记和射线；驱动带平滑、限位和震屏的 2D 相机。", CodeLabel: "Go", Code: `import "github.com/nsgo-dev/nsgo-game/pkg/tilemap"`},
		{ID: "寻路", Group: "功能", Title: "寻路", File: "pathfind.md", Intro: "确定性的 2D 寻路：网格 A* 带视线平滑，支持六边形和交错拓扑，还有 HPA 分层寻路、JPS 跳点搜索和通用图搜索。不使用后台 goroutine，也没有隐藏的全局随机。", CodeLabel: "Go", Code: `import "github.com/nsgo-dev/nsgo-game/pkg/pathfind"`},
		{ID: "粒子", Group: "功能", Title: "粒子", File: "particles.md", Intro: "两个字段和 Seed 相同、用相同 dt 步进的发射器，会产生逐位相同的粒子和绘制操作，所以粒子效果也能参与回放和测试。", CodeLabel: "Go", Code: `import "github.com/nsgo-dev/nsgo-game/pkg/particles"`},
		{ID: "音频", Group: "功能", Title: "音频", File: "sound.md", Intro: "在 NSGo 的 audio 包之上提供持久音量 Mixer、限制并发数的音效、交叉淡入的音乐和切到后台自动静音。音频文件放在 resources/ 下，支持 WAV、AAC（.m4a）和 MP3。", CodeLabel: "Go", Code: `import "github.com/nsgo-dev/nsgo-game/pkg/sound"`},
		{ID: "联机", Group: "功能", Title: "联机", File: "netplay.md", Intro: "所有传输层实现同一个非阻塞的 Transport 接口：Send、Recv、LocalID、Peers、Close，提供可靠有序、不可靠、不可靠有序等通道。", CodeLabel: "Go", Code: `import "github.com/nsgo-dev/nsgo-game/pkg/online/netplay"`},
		{ID: "构建目标", Group: "发布", Title: "构建目标", File: "platforms.md", Intro: "NSGo Game 有六个主要构建目标：macOS、Windows、Linux、iOS、Android 和 Web；也能编译到 NSGo 的实验性目标，比如鸿蒙、tvOS、watchOS、小程序和小游戏，但功能和测试覆盖因目标而异。", CodeLabel: "终端", Code: "go tool nsgo build -target web\ngo tool nsgo build -target windows_x64"},
		{ID: "云存档", Group: "发布", Title: "云存档", File: "cloudsave.md", Intro: "云存档是服务端代码，游戏客户端只需要引入 liveops。它不自己管账号，而是离线校验账号服务签发的令牌，按账号 ID 存放每个玩家的存档槽。生产环境用 Postgres，本地开发用 SQLite。"},
		{ID: "排行榜", Group: "发布", Title: "排行榜", File: "leaderboard.md", Intro: "一个目录把游戏里每块榜单的名字，对应到它在各个平台服务上的登记项。", CodeLabel: "Go", Code: `import "github.com/nsgo-dev/nsgo-game/pkg/online/leaderboard"`},
	}
}

func defaultLibraryGames() []LibraryGame {
	return []LibraryGame{
		{
			ID: "orbit", Title: "星环学院",
			Description: "二次元魔法学院里的俯视角竞技场生存游戏，法器自动环绕出击。12 分钟一局，三位角色各有一套法器流派。",
			Developer:   "NSGo Game contributors", Repo: "nsgo-dev/orbit-academy-game", Engine: "NSGo v0.5.1-nightly.20261204",
			Platforms: "Web · Windows · macOS", Version: "0.6.0", WebURL: "orbit-academy.nsgo.games",
			Mine: true, Favorite: true, State: GameWeb, AccentColor: 0x3B82F6,
		},
		{
			ID: "ember", Title: "余烬守望",
			Description: "十二分钟的类幸存者：在灰烬森林里守住最后一簇余烬，活到天亮。",
			Developer:   "NSGo Game contributors", Repo: "nsgo-dev/game-ember-vigil", Engine: "NSGo v0.3.4",
			Platforms: "Windows · macOS", Version: "1.0.1",
			Mine: true, Favorite: true, State: GameInstalled, AccentColor: 0xE05A47,
		},
		{
			ID: "sandial", Title: "沙晷",
			Description: "横版肉鸽动作：被时间残响困住的拾遗者，一遍遍横穿干涸的大陆。",
			Developer:   "NSGo Game contributors", Repo: "nsgo-dev/game-sandial", Engine: "NSGo v0.4.1-nightly.20261202",
			Platforms: "Windows · macOS · Linux", Version: "0.3.0",
			Mine: true, Favorite: false, State: GameUpdate, AccentColor: 0xD99B52,
		},
		{
			ID: "starburst", Title: "Starburst",
			Description: "双摇杆竞技场射击，一个 sprite.Batch 画 1000 多个精灵和子弹。",
			Developer:   "nsgo-dev", Repo: "nsgo-dev/nsgo-game · examples/starburst", Engine: "NSGo Game v0.4.0-rc.3",
			Platforms: "Windows · macOS · Linux · Web", Version: "examples", Packages: "sprite · particles · physics",
			DemoID: "starburst", State: GameDownloading, Progress: 62, AccentColor: 0x06B6D4,
		},
		{
			ID: "caverun", Title: "Cave Run",
			Description: "横版平台跳跃：穿过三间洞穴、收集宝石、躲开岩浆，带触屏方向键。",
			Developer:   "nsgo-dev", Repo: "nsgo-dev/nsgo-game · examples/caverun", Engine: "NSGo Game v0.4.0-rc.3",
			Platforms: "Windows · macOS · Linux · Web", Version: "examples", Packages: "tilemap · sprite · input",
			DemoID: "caverun", State: GameInstalled, AccentColor: 0xE67E22,
		},
		{
			ID: "cryptquest", Title: "CryptQuest",
			Description: "俯视角地牢冒险，骷髅守卫用 A* 绕墙追人，六个平台都能构建。",
			Developer:   "nsgo-dev", Repo: "nsgo-dev/nsgo-game · examples/cryptquest", Engine: "NSGo Game v0.4.0-rc.3",
			Platforms: "Windows · macOS · Linux · Web · Android · iOS", Version: "examples", Packages: "pathfind · flow · tilemap",
			DemoID: "cryptquest", Favorite: true, State: GameInstalled, AccentColor: 0x8B5CF6,
		},
		{
			ID: "slidegem", Title: "SlideGem",
			Description: "6×6 滑动三消，关卡写在 level.yaml 里，不依赖任何外部素材。",
			Developer:   "nsgo-dev", Repo: "nsgo-dev/nsgo-game · examples/slidegem", Engine: "NSGo Game v0.4.0-rc.3",
			Platforms: "Windows · macOS · Linux · Web", Version: "examples", Packages: "match3 · random",
			DemoID: "slidegem", State: GameNotInstalled, AccentColor: 0xEC4899,
		},
	}
}

func defaultActivity() []ActivityItem {
	return []ActivityItem{
		{ProjectID: "orbit", Text: "小莫 在 星环学院 合并了：支持构建成微信小游戏（#68）", Detail: "feat: build as a WeChat mini game (#68)", When: "3 天前"},
		{ProjectID: "orbit", Text: "星环学院 网页版自动部署完成", Detail: "orbit-academy.nsgo.games", When: "3 天前"},
		{ProjectID: "sandial", Text: "ONEO 在 沙晷 更新了更新日志", Detail: "docs: credit the rebalance changelog fragment to #147", When: "4 天前"},
		{ProjectID: "ember", Text: "ONEO 在 余烬守望 更新了更新日志", Detail: "docs: credit the release pull request in the changelog", When: "8 天前"},
	}
}

func defaultKilnNodes() []KilnNode {
	return []KilnNode{
		{ID: "scene", Label: "pelican.scene", Depth: 0, Kind: "场景", Group: "", Props: [][2]string{{"对象", "120"}, {"可绘制", "56"}, {"网格", "31"}, {"材质", "11"}, {"顶点", "10,387"}, {"三角面", "16,458"}, {"尺寸", "4.0 × 1.62 × 4.0 m"}, {"动画", "2.0 s · 12 fps · 循环"}}},
		{ID: "cam", Label: "cam", Depth: 1, Kind: "相机", Group: "cam", Props: [][2]string{{"位置", "1.35, 1.20, 2.90"}, {"旋转", "x −0.124 · y 0.436"}, {"视角", "35°"}, {"近 / 远", "0.1 / 1000 m"}, {"当前相机", "是"}}},
		{ID: "sun", Label: "sun", Depth: 1, Kind: "灯光", Group: "sun", Props: [][2]string{{"类型", "directional"}, {"颜色", "#fff4e0"}, {"强度", "3"}, {"阴影", "开 · 512 px"}, {"每像素", "0.0127 m"}}},
		{ID: "ground", Label: "ground", Depth: 1, Kind: "网格", Group: "ground", Props: [][2]string{{"网格", "plane"}, {"缩放", "4 × 4"}, {"材质", "ground"}}},
		{ID: "bike", Label: "bike", Depth: 1, Kind: "组", Group: "bike", Isolate: "bike", Props: [][2]string{{"朝向", "+X，右侧朝 +Z"}, {"车架", "csg 圆柱 union"}, {"材质", "frame · steel · tire · seat"}, {"动画", "ride.animation.yaml"}}},
		{ID: "wheel_rear", Label: "wheel_rear", Depth: 2, Kind: "组", Group: "bike", Isolate: "wheel_rear", Props: [][2]string{{"位置", "−0.52, 0.34, 0"}, {"旋转轴", "本地 Z"}, {"材质", "tire · steel"}}},
		{ID: "wheel_front", Label: "wheel_front", Depth: 2, Kind: "组", Group: "bike", Isolate: "bike", Props: [][2]string{{"位置", "0.52, 0.34, 0"}, {"旋转轴", "本地 Z"}, {"材质", "tire · steel"}}},
		{ID: "crank", Label: "crank", Depth: 2, Kind: "组", Group: "bike", Isolate: "crank", Props: [][2]string{{"位置", "−0.06, 0.30, 0"}, {"旋转轴", "本地 Z"}, {"子对象", "pedal_r · pedal_l"}}},
		{ID: "pedal_r", Label: "pedal_r", Depth: 3, Kind: "组", Group: "bike", Isolate: "crank", Props: [][2]string{{"位置", "0.16, 0, 0.125"}, {"父对象", "crank"}, {"IK 目标", "ankle_r"}}},
		{ID: "pedal_l", Label: "pedal_l", Depth: 3, Kind: "组", Group: "bike", Isolate: "crank", Props: [][2]string{{"父对象", "crank"}, {"IK 目标", "ankle_l"}}},
		{ID: "pelican", Label: "pelican", Depth: 1, Kind: "组", Group: "pelican", Isolate: "pelican", Props: [][2]string{{"位置", "−0.24, 0.90, 0"}, {"材质", "feather · beak · pouch · leg · eye"}, {"动画", "ride.animation.yaml"}}},
		{ID: "neck", Label: "neck", Depth: 2, Kind: "骨骼", Group: "pelican", Isolate: "pelican", Props: [][2]string{{"位置", "0.17, 0.28, 0"}, {"子对象", "head"}}},
		{ID: "head", Label: "head", Depth: 3, Kind: "骨骼", Group: "pelican", Isolate: "head", Props: [][2]string{{"位置", "0.02, 0.34, 0"}, {"子对象", "bill"}}},
		{ID: "bill", Label: "bill", Depth: 4, Kind: "组", Group: "pelican", Isolate: "head", Props: [][2]string{{"位置", "0.06, 0, 0"}, {"旋转", "z −0.35"}, {"材质", "beak"}}},
		{ID: "pouch", Label: "pouch", Depth: 5, Kind: "网格", Group: "pelican", Isolate: "head", Props: [][2]string{{"材质", "pouch"}, {"csg", "union"}}},
		{ID: "hip_r", Label: "hip_r", Depth: 2, Kind: "骨骼", Group: "pelican", Isolate: "pelican", Props: [][2]string{{"位置", "0.06, 0.02, 0.09"}, {"链", "hip_r → knee_r → ankle_r"}}},
		{ID: "knee_r", Label: "knee_r", Depth: 3, Kind: "骨骼", Group: "pelican", Isolate: "pelican", Props: [][2]string{{"位置", "0.10, −0.408, 0"}, {"父对象", "hip_r"}}},
		{ID: "ankle_r", Label: "ankle_r", Depth: 4, Kind: "骨骼", Group: "pelican", Isolate: "pelican", Props: [][2]string{{"位置", "−0.10, −0.408, 0"}, {"跟随", "pedal_r"}}},
		{ID: "hip_l", Label: "hip_l", Depth: 2, Kind: "骨骼", Group: "pelican", Isolate: "pelican", Props: [][2]string{{"链", "hip_l → knee_l → ankle_l"}}},
		{ID: "knee_l", Label: "knee_l", Depth: 3, Kind: "骨骼", Group: "pelican", Isolate: "pelican", Props: [][2]string{{"父对象", "hip_l"}}},
		{ID: "ankle_l", Label: "ankle_l", Depth: 4, Kind: "骨骼", Group: "pelican", Isolate: "pelican", Props: [][2]string{{"跟随", "pedal_l"}}},
	}
}

func defaultKilnMaterials() []KilnMaterial {
	return []KilnMaterial{
		{ID: "feather", Name: "Feather", BaseColor: "#f4f1ea", ColorHex: 0xF4F1EA, Roughness: "0.75", Metallic: "0"},
		{ID: "beak", Name: "Beak", BaseColor: "#f2a93a", ColorHex: 0xF2A93A, Roughness: "0.45", Metallic: "0"},
		{ID: "pouch", Name: "Pouch", BaseColor: "#ee8a4a", ColorHex: 0xEE8A4A, Roughness: "0.55", Metallic: "0"},
		{ID: "leg", Name: "Leg", BaseColor: "#e07a3a", ColorHex: 0xE07A3A, Roughness: "0.6", Metallic: "0"},
		{ID: "eye", Name: "Eye", BaseColor: "#121214", ColorHex: 0x121214, Roughness: "0.2", Metallic: "0"},
		{ID: "frame", Name: "Frame", BaseColor: "#c8323c", ColorHex: 0xC8323C, Roughness: "0.4", Metallic: "0"},
		{ID: "steel", Name: "Steel", BaseColor: "#c4c8cf", ColorHex: 0xC4C8CF, Roughness: "0.3", Metallic: "0.8"},
		{ID: "tire", Name: "Tire", BaseColor: "#1f1f24", ColorHex: 0x1F1F24, Roughness: "0.85", Metallic: "0"},
		{ID: "seat", Name: "Seat", BaseColor: "#2b2b30", ColorHex: 0x2B2B30, Roughness: "0.7", Metallic: "0"},
		{ID: "reflector", Name: "Reflector", BaseColor: "#f5c518", ColorHex: 0xF5C518, Roughness: "0.3", Metallic: "0"},
		{ID: "ground", Name: "Ground", BaseColor: "#93a37a", ColorHex: 0x93A37A, Roughness: "0.95", Metallic: "0"},
	}
}

func defaultKilnOutputs() []KilnOutput {
	return []KilnOutput{
		{ID: "frames", Label: "动画 GIF", Command: "kiln frames -gif -size 960x540", DoneNote: "24 帧 · out/pelican-frames/"},
		{ID: "views", Label: "多视角", Command: "kiln views", DoneNote: "6 个视角 · out/pelican-views.png"},
		{ID: "turntable", Label: "转台", Command: "kiln turntable -gif", DoneNote: "360° · out/pelican-turntable.gif"},
		{ID: "sprite", Label: "精灵表 · 8 方向", Command: "kiln sprite -dirs 8 -size 128x128", DoneNote: "8 方向 × 24 帧 · out/pelican-sprite.png + .json"},
		{ID: "bake", Label: "烘焙光照", Command: "kiln bake", DoneNote: "pelican.scene.lightmaps.yaml 已写入场景旁边"},
		{ID: "export", Label: "导出 glTF", Command: "kiln export -o pelican.glb", DoneNote: "pelican.glb · 含 ride、spin 两段动画"},
	}
}

// readLiveDocExcerpt tries to load the first paragraph from DocsDir/<lang>/<file>.
func readLiveDocExcerpt(docsDir string, lang Language, file string) string {
	if docsDir == "" || file == "" {
		return ""
	}
	sub := "zh"
	if lang == LanguageEN {
		sub = "en"
	}
	raw, err := os.ReadFile(filepath.Join(docsDir, sub, file))
	if err != nil && sub != "en" {
		raw, err = os.ReadFile(filepath.Join(docsDir, "en", file))
	}
	if err != nil {
		return ""
	}
	text := strings.ReplaceAll(string(raw), "\r\n", "\n")
	if rest, ok := strings.CutPrefix(text, "---\n"); ok {
		if _, body, ok := strings.Cut(rest, "\n---\n"); ok {
			text = body
		}
	}
	lines := strings.Split(text, "\n")
	var paras []string
	var cur []string
	inCode := false
	for _, line := range lines {
		trim := strings.TrimSpace(line)
		if strings.HasPrefix(trim, "```") {
			inCode = !inCode
			continue
		}
		if inCode || strings.HasPrefix(trim, "#") || strings.HasPrefix(trim, "|") || strings.HasPrefix(trim, ">") {
			continue
		}
		if trim == "" {
			if len(cur) > 0 {
				paras = append(paras, strings.Join(cur, " "))
				cur = nil
				if len(paras) >= 2 {
					break
				}
			}
			continue
		}
		cur = append(cur, trim)
	}
	if len(cur) > 0 && len(paras) < 2 {
		paras = append(paras, strings.Join(cur, " "))
	}
	return strings.Join(paras, "\n\n")
}
