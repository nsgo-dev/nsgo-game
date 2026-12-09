package launcher

import "strings"

// tr returns the localized string for key based on the launcher's active language.
// Simplified Chinese is the default matching the launcher design specification;
// English provides a full translation for international users.
func (l *Launcher) appBrandSuffix() string {
	switch l.Language() {
	case LanguageEN:
		return "Launcher"
	case LanguageZHTW:
		return "啟動器"
	case LanguageJA:
		return "ランチャー"
	default:
		return "启动器"
	}
}

func (l *Launcher) appDisplayName() string {
	return "NSGo " + l.appBrandSuffix()
}

func (l *Launcher) tr(zh, en string) string {
	if l.Language() == LanguageEN {
		return en
	}
	return zh
}

// trLocked returns the localized string when the caller already holds l.mu.
func (l *Launcher) trLocked(zh, en string) string {
	if l.cfg != nil && l.cfg.Language == LanguageEN {
		return en
	}
	return zh
}

func (l *Launcher) viewTitle(v View) string {
	switch v {
	case ViewHome:
		return l.tr("工作台", "Workspace")
	case ViewProject:
		return l.tr("项目详情", "Project")
	case ViewEngine:
		return l.tr("引擎", "Engines")
	case ViewKiln:
		return l.tr("建模", "Modeling")
	case ViewDemos:
		return l.tr("示例", "Examples")
	case ViewTemplates:
		return l.tr("模板", "Templates")
	case ViewComponents:
		return l.tr("组件", "Components")
	case ViewDocs:
		return l.tr("文档", "Docs")
	case ViewLibrary:
		return l.tr("游戏库", "Library")
	case ViewProfile:
		return l.tr("个人中心", "Profile")
	case ViewPlugins:
		return l.tr("插件", "Plugins")
	case ViewCommunity:
		return l.tr("社区项目", "Community")
	case ViewPluginHost:
		if pv, ok := l.ActivePluginView(); ok {
			return l.loc(pv.Title, pv.TitleEN)
		}
		return l.tr("插件视图", "Plugin View")
	case ViewSettings:
		return l.tr("设置", "Settings")
	default:
		return l.tr("工作台", "Workspace")
	}
}

// localized returns textEN when en is set and textEN is not empty, and text otherwise. Plugin contributions and templates carry an optional English variant next to their default text, and this is how every view picks between the two.
func localized(en bool, text, textEN string) string {
	if en && textEN != "" {
		return textEN
	}
	return text
}

// loc returns text, or its English variant textEN when the launcher is in English and textEN is set.
func (l *Launcher) loc(text, textEN string) string {
	return localized(l.Language() == LanguageEN, text, textEN)
}

// locLocked is loc for callers that already hold l.mu.
func (l *Launcher) locLocked(text, textEN string) string {
	return localized(l.cfg != nil && l.cfg.Language == LanguageEN, text, textEN)
}

// localizedTemplate returns the title, summary and tags of t in English when en is set, falling back to the Chinese fields when an English one is empty.
func localizedTemplate(t Template, en bool) (title, summary, tags string) {
	return localized(en, t.Name, t.TitleEN), localized(en, t.Description, t.SummaryEN), localized(en, t.Tags, t.TagsEN)
}

// templateTitle returns the title of t in the launcher's active language, the label every view shows for a template.
func (l *Launcher) templateTitle(t Template) string {
	title, _, _ := localizedTemplate(t, l.Language() == LanguageEN)
	return title
}

// templateTitleLocked is templateTitle for callers that already hold l.mu.
func (l *Launcher) templateTitleLocked(t Template) string {
	title, _, _ := localizedTemplate(t, l.cfg != nil && l.cfg.Language == LanguageEN)
	return title
}

// profileDisplayName returns the profile name to show, or a neutral localized label when the developer has not set one.
func (l *Launcher) profileDisplayName(name string) string {
	if strings.TrimSpace(name) == "" {
		return l.tr("未设置名称", "No name set")
	}
	return name
}

// profileInitial returns the avatar letter for a profile name, or "" when the profile has no name, so the avatar stays blank rather than showing a letter that belongs to nobody.
func profileInitial(name string) string {
	r := []rune(strings.TrimSpace(name))
	if len(r) == 0 {
		return ""
	}
	return strings.ToUpper(string(r[0]))
}
