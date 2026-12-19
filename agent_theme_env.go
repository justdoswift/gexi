package main

import "github.com/egoist/mygo"

// The theme environment handed to programs Gexi starts in a pane. Sweet uses
// these semantic colors to paint its accents with the same palette as the
// window instead of relying on the terminal's fixed ANSI palette.
const (
	themeEnvAccent  = "GEXI_THEME_ACCENT"
	themeEnvSuccess = "GEXI_THEME_SUCCESS"
	themeEnvWarning = "GEXI_THEME_WARNING"
	themeEnvDanger  = "GEXI_THEME_DANGER"
)

// themeEnv formats a chrome palette as environment entries. The semantic
// roles are Gexi's: SystemAccent is the picked theme's accent, Working is its
// success color, Waiting its warning and Danger its failure color.
func themeEnv(tk tokens) []string {
	return []string{
		themeEnvAccent + "=" + colorHex(tk.SystemAccent),
		themeEnvSuccess + "=" + colorHex(tk.Working),
		themeEnvWarning + "=" + colorHex(tk.Waiting),
		themeEnvDanger + "=" + colorHex(tk.Danger),
	}
}

// currentThemeDark reports the appearance a new child should use without
// blocking when no app loop is running: the drawn palette first, then the
// live module only once the app is ready, and the saved appearance last.
func (w *workspace) currentThemeDark() bool {
	if w.appear.set {
		return w.appear.seen.Dark
	}
	if mygo.App.IsReady() {
		return mygo.Theme.IsDark()
	}
	if w.settings.Appearance == appearanceLight {
		return false
	}
	return true
}

// agentThemeEnv is the current appearance's palette for a child process. The
// terminal already follows live appearance changes for ANSI colors; spawning
// a new pane picks up the theme active at that moment.
func (w *workspace) agentThemeEnv() []string {
	return themeEnv(w.appearanceTokens(w.currentThemeDark()))
}
