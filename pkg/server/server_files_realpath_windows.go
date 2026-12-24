//go:build windows

package server

import (
	"strings"

	"golang.org/x/sys/windows"
)

// extendedPrefix and extendedUNCPrefix open the extended-length spelling of a
// path (`\\?\C:\x`, `\\?\UNC\host\share`) the system answers with.
const (
	extendedPrefix    = `\\?\`
	extendedUNCPrefix = `\\?\UNC\`
	devicePrefix      = `\\.\`
)

// finishRealPath completes filepath.EvalSymlinks for an existing path. Go
// leaves a directory junction (a mount-point reparse point) unfollowed and
// fails on a path that goes through one, so a project root that is a junction, or a junction inside the project onto a
// folder outside it, would be judged by its own name rather than by the folder
// it stands for. The final path the system reports for the open file follows
// every reparse point and names the entry in the spelling on disk, long names
// and case included. p is returned as it is when the system cannot say.
//
// A path already in the extended-length spelling (or a device path) is left
// as it is: the open contract does not normalise it (ST-2.18), so it stays
// outside the project.
func finishRealPath(p string) string {
	if strings.HasPrefix(p, extendedPrefix) || strings.HasPrefix(p, devicePrefix) {
		return p
	}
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

// trimExtendedPrefix turns the `\\?\C:\x` the system answers into `C:\x`, and
// `\\?\UNC\host\share` into `\\host\share`.
func trimExtendedPrefix(p string) string {
	switch {
	case strings.HasPrefix(p, extendedUNCPrefix):
		return `\\` + p[len(extendedUNCPrefix):]
	case strings.HasPrefix(p, extendedPrefix):
		return p[len(extendedPrefix):]
	}
	return p
}
