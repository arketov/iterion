package model

import "strings"

// SessionKeys are the keys under which e holds a conversation of runID.
func SessionKeys(e *ClawExecutor, runID string) []string {
	e.sessions.mu.Lock()
	defer e.sessions.mu.Unlock()
	prefix := sessionKey(runID, "")
	var keys []string
	for stored := range e.sessions.sessions {
		if key, ok := strings.CutPrefix(stored, prefix); ok {
			keys = append(keys, key)
		}
	}
	return keys
}
