package launcher

// tr returns the localized string for key based on the launcher's active language.
// Simplified Chinese is the default matching the launcher design specification;
// English provides a full translation for international users.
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
	case ViewDocs:
		return l.tr("文档", "Docs")
	case ViewLibrary:
		return l.tr("游戏库", "Library")
	case ViewProfile:
		return l.tr("个人中心", "Profile")
	case ViewPlugins:
		return l.tr("插件", "Plugins")
	case ViewPluginHost:
		if pv, ok := l.ActivePluginView(); ok {
			return pv.Title
		}
		return l.tr("插件视图", "Plugin View")
	case ViewSettings:
		return l.tr("设置", "Settings")
	default:
		return l.tr("工作台", "Workspace")
	}
}

// localizedTemplate returns the title, summary and tags of t in English when en is set, falling back to the Chinese fields when an English one is empty.
func localizedTemplate(t Template, en bool) (title, summary, tags string) {
	title, summary, tags = t.Name, t.Description, t.Tags
	if !en {
		return title, summary, tags
	}
	if t.TitleEN != "" {
		title = t.TitleEN
	}
	if t.SummaryEN != "" {
		summary = t.SummaryEN
	}
	if t.TagsEN != "" {
		tags = t.TagsEN
	}
	return title, summary, tags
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
