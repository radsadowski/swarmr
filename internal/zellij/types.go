package zellij

import (
	"fmt"
	"strconv"
	"strings"
)

// Session is one entry of `zellij list-sessions -n`.
type Session struct {
	Name    string
	Exited  bool
	Current bool
}

// Pane mirrors one object of `zellij action list-panes --json`
// (verified against zellij 0.45.1).
type Pane struct {
	ID          int    `json:"id"`
	IsPlugin    bool   `json:"is_plugin"`
	IsFocused   bool   `json:"is_focused"`
	IsFloating  bool   `json:"is_floating"`
	Exited      bool   `json:"exited"`
	Title       string `json:"title"`
	TabID       int    `json:"tab_id"`
	TabPosition int    `json:"tab_position"`
	TabName     string `json:"tab_name"`
	PaneCommand string `json:"pane_command"`
	PaneCwd     string `json:"pane_cwd"`
}

// IDString returns the canonical pane id form zellij actions accept:
// terminal_<id>.
func (p Pane) IDString() string {
	return fmt.Sprintf("terminal_%d", p.ID)
}

// Tab mirrors one object of `zellij action list-tabs --json`.
type Tab struct {
	Position    int    `json:"position"`
	Name        string `json:"name"`
	Active      bool   `json:"active"`
	TabID       int    `json:"tab_id"`
	HasBell     bool   `json:"has_bell_notification"`
}

// NewTabOpts configures NewTab.
type NewTabOpts struct {
	// Session targets a zellij session by name. Empty means the current one.
	Session string
	Name    string
	Cwd     string
	Cmd     []string
	// CloseOnExit closes the pane when the command exits.
	CloseOnExit bool
}

// ParsePaneID accepts "terminal_7", "plugin_7" and "7", and returns 7.
func ParsePaneID(s string) (int, error) {
	if i := strings.LastIndexByte(s, '_'); i >= 0 {
		s = s[i+1:]
	}
	id, err := strconv.Atoi(s)
	if err != nil {
		return 0, fmt.Errorf("invalid pane id %q", s)
	}
	return id, nil
}
