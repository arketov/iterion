package ir

import "strings"

// validateWorkspaceTracking enforces that workspace_tracking is one of on|off.
// Unset is valid and inherits; the comparison is case-insensitive. A typo is an
// error because it would read as "inherit" — and so as `on` by default —
// leaving the captures running for a bot that meant to switch them off.
func (c *compiler) validateWorkspaceTracking(w *Workflow) {
	switch strings.ToLower(strings.TrimSpace(w.WorkspaceTracking)) {
	case "", "on", "off":
		return
	}
	c.errorfAtProperty(DiagInvalidWorkspaceTracking, "workflow", w.Name, "workspace_tracking",
		"workflow %q has invalid workspace_tracking %q; valid values are on, off",
		w.Name, w.WorkspaceTracking)
}
