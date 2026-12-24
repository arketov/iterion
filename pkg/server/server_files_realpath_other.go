//go:build !windows

package server

// finishRealPath is the identity off Windows: filepath.EvalSymlinks already
// follows every link there.
func finishRealPath(p string) string { return p }
