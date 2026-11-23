//go:build windows

package server

import (
	"strings"

	"golang.org/x/sys/windows"
)

// finishRealPath completes filepath.EvalSymlinks for an existing path. Go
// leaves a directory junction (a mount-point reparse point) unfollowed, so a
// project root that is a junction, or a junction inside the project onto a
// folder outside it, would be judged by its own name rather than by the folder
// it stands for. The final path the system reports for the open file follows
// every reparse point and names the entry in the spelling on disk, long names
// and case included. p is returned as it is when the system cannot say.
func finishRealPath(p string) string {
	name, err := windows.UTF16PtrFromString(p)
	if err != nil {
		return p
	}
	// FILE_FLAG_BACKUP_SEMANTICS: a directory opens only with it. No access
	// rights are asked of the file, only its attributes' handle.
	h, err := windows.CreateFile(name, 0,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return p
	}
	defer windows.CloseHandle(h)
	buf := make([]uint16, 1024)
	for {
		n, err := windows.GetFinalPathNameByHandle(h, &buf[0], uint32(len(buf)), 0)
		if err != nil || n == 0 {
			return p
		}
		if int(n) < len(buf) {
			return trimExtendedPrefix(windows.UTF16ToString(buf[:n]))
		}
		buf = make([]uint16, n+1)
	}
}

// trimExtendedPrefix turns the `\?\C:\x` the system answers into `C:\x`, and
// `\?\UNC\host\share` into `\host\share`.
func trimExtendedPrefix(p string) string {
	switch {
	case strings.HasPrefix(p, `\?\UNC\`):
		return `\` + p[len(`\?\UNC\`):]
	case strings.HasPrefix(p, `\?\`):
		return p[len(`\?\`):]
	}
	return p
}
