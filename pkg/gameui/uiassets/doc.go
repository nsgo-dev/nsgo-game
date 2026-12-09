// Package uiassets applies the text files that pkg/resource and pkg/animclip load to gameui: themes and label styles onto gameui.Theme and gameui.Label, and animation clips onto the nodes of a gameui.BuiltScreen.
//
// It is the only bridge between those packages and gameui, so pkg/resource and pkg/animclip stay free of gameui and of the windowing packages gameui links (nsgo/desktop and nsgo/ui), and headless programs that load scenes and resources never link them.
package uiassets
