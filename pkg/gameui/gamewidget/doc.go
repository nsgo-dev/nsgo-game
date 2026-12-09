// Package gamewidget is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package gamewidget holds the widgets, themes, screen files, layers and menus of package gameui without importing NSGo's desktop or ui packages, so packages such as resource and animclip, and headless programs built on them, can use gameui's types without linking windowing code. Package gameui re-exports every identifier here under the same name and adds the desktop integrations (GuardQuit, QuitConfirmation and TitleBarDragRegion); games normally import gameui.
package gamewidget
