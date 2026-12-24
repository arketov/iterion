package server

import (
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// The Windows cases of the open-by-absolute-path contract (ST-2.16, 2.17, 2.18,
// 2.21): the spelling of the request (drive letter, case, separators, dots,
// short names, junctions) does not change the verdict, and the answer names the
// file in the spelling on disk. Run on a Windows host only (the file name
// builds nowhere else); the CI does not run it.

// openAbsJunction makes a directory junction at link to target, skipping the
// test when the host does not let it.
func openAbsJunction(t *testing.T, link, target string) {
	t.Helper()
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, target).CombinedOutput(); err != nil {
		t.Skipf("no junction on this host: %v: %s", err, out)
	}
}

// openAbsShortPath is the 8.3 form of p, "" when the volume has none.
func openAbsShortPath(p string) string {
	in, err := syscall.UTF16PtrFromString(p)
	if err != nil {
		return ""
	}
	buf := make([]uint16, syscall.MAX_PATH*4)
	n, err := syscall.GetShortPathName(in, &buf[0], uint32(len(buf)))
	if err != nil || n == 0 || int(n) > len(buf) {
		return ""
	}
	return syscall.UTF16ToString(buf[:n])
}

// mixSeparators alternates `/` and `\` along the path.
func mixSeparators(p string) string {
	b := []byte(p)
	flip := true
	for i, c := range b {
		if c == '\\' {
			if flip {
				b[i] = '/'
			}
			flip = !flip
		}
	}
	return string(b)
}

// ST-2.16: every spelling of the table answers 200 with `Sub/Flow.bot` as it is
// written on disk.
func TestOpenAbsolute_WindowsSpellingsOfTheSamePathAnswerTheOnDiskName(t *testing.T) {
	f := newOpenAbsFixture(t)
	onDisk := f.abs("Sub/Flow.bot")
	lowerDrive := strings.ToLower(onDisk[:1]) + onDisk[1:]

	type row struct {
		name string
		srv  *Server
		path string
	}
	rows := []row{
		{"1 as on disk", f.srv, onDisk},
		{"2 lower-case drive letter", f.srv, lowerDrive},
		{"3 all lower case", f.srv, strings.ToLower(onDisk)},
		{"4 all upper case", f.srv, strings.ToUpper(onDisk)},
		{"5 forward slashes", f.srv, filepath.ToSlash(onDisk)},
		{"6 mixed separators", f.srv, mixSeparators(onDisk)},
		{"7 root handed over in another spelling", &Server{cfg: Config{WorkDir: strings.ToUpper(f.root)}}, onDisk},
		{"9 dot segments", f.srv, f.root + `\Sub\..\Sub\.\Flow.bot`},
	}

	// 8: the root is a junction; the path goes by the real folder and by the
	// junction.
	junction := filepath.Join(f.base, "junction-to-proj")
	openAbsJunction(t, junction, f.root)
	jsrv := &Server{cfg: Config{WorkDir: junction}}
	rows = append(rows,
		row{"8 root through a junction, path by the real folder", jsrv, onDisk},
		row{"8 root through a junction, path by the junction", jsrv, filepath.Join(junction, "Sub", "Flow.bot")},
	)

	// 10: short names in the root and in the path (skipped where the volume
	// has none).
	if short := openAbsShortPath(f.abs("Sub")); short != "" && !strings.EqualFold(short, f.abs("Sub")) {
		rows = append(rows, row{"10 8.3 names", &Server{cfg: Config{WorkDir: openAbsShortPath(f.root)}}, filepath.Join(short, "Flow.bot")})
	} else {
		t.Log("row 10 skipped: the volume has no 8.3 names")
	}

	for _, r := range rows {
		a := openAbs(t, r.srv, r.path)
		if a.Code != 200 || a.Path != "Sub/Flow.bot" {
			t.Errorf("row %s (%q): status %d path %q, want 200 Sub/Flow.bot; body %s", r.name, r.path, a.Code, a.Path, a.Raw)
		}
	}
}

// ST-2.17: a file outside in the spellings 2–5, the neighbour sharing the
// project's name prefix and a junction inside the project onto a folder outside
// are all outside the project.
func TestOpenAbsolute_WindowsFilesOutsideStayOutsideInEverySpelling(t *testing.T) {
	f := newOpenAbsFixture(t)
	out := filepath.Join(f.outside, "Out.bot")
	lowerDrive := strings.ToLower(out[:1]) + out[1:]
	for name, p := range map[string]string{
		"lower-case drive":  lowerDrive,
		"all lower case":    strings.ToLower(out),
		"all upper case":    strings.ToUpper(out),
		"forward slashes":   filepath.ToSlash(out),
		"neighbour":         filepath.Join(f.neighbour, "Near.bot"),
		"neighbour upper":   strings.ToUpper(filepath.Join(f.neighbour, "Near.bot")),
		"missing neighbour": filepath.Join(f.neighbour, "Missing.bot"),
		"missing outside":   filepath.Join(f.outside, "Missing.bot"),
	} {
		f.wantOutside(t, name, openAbs(t, f.srv, p))
	}

	junction := f.abs("JunctionOut")
	openAbsJunction(t, junction, f.outside)
	f.wantOutside(t, "junction absolute", openAbs(t, f.srv, filepath.Join(junction, "Out.bot")))
	f.wantOutside(t, "junction relative", openAbs(t, f.srv, "JunctionOut/Out.bot"))
}

// ST-2.18: the extended-length prefix is not normalised; the answer is the safe
// refusal. The test pins the boundary, not a guarantee.
func TestOpenAbsolute_WindowsExtendedPrefixIsOutsideProject(t *testing.T) {
	f := newOpenAbsFixture(t)
	f.wantOutside(t, `\\?\ prefix`, openAbs(t, f.srv, `\\?\`+f.abs("Sub/Flow.bot")))
}

// ST-2.21: a link to a file inside the project, requested by its name in
// another case, is named by the directory entry's spelling.
func TestOpenAbsolute_WindowsLinkNameKeepsTheDirectoryEntrySpelling(t *testing.T) {
	f := newOpenAbsFixture(t)
	openAbsLink(t, f.abs("Sub/Flow.bot"), f.abs("Alias.bot"))
	for _, p := range []string{strings.ToLower(f.abs("Alias.bot")), strings.ToUpper(f.abs("Alias.bot")), f.abs("Alias.bot")} {
		a := openAbs(t, f.srv, p)
		if a.Code != 200 || a.Path != "Alias.bot" {
			t.Errorf("%q: status %d path %q, want 200 Alias.bot; body %s", p, a.Code, a.Path, a.Raw)
		}
	}
}
