package server

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

// trimExtendedPrefix: the extended-length spellings the system answers lose
// their prefix, a UNC path keeps both leading backslashes, an ordinary path is
// left alone.
func TestTrimExtendedPrefix_DropsThePrefixAndKeepsUNCShape(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{`\\?\C:\x`, `C:\x`},
		{`\\?\UNC\h\s\x`, `\\h\s\x`},
		{`C:\x`, `C:\x`},
		{`\\h\s\x`, `\\h\s\x`},
		{`\?\C:\x`, `\?\C:\x`},
		{``, ``},
	} {
		if got := trimExtendedPrefix(c.in); got != c.want {
			t.Errorf("trimExtendedPrefix(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// finishRealPath answers one spelling for every way of naming the same file:
// no extended prefix, the on-disk case, a junction followed, 8.3 names long.
func TestFinishRealPath_OneOnDiskSpellingForEveryNameOfTheFile(t *testing.T) {
	f := newOpenAbsFixture(t)
	onDisk := f.abs("Sub/Flow.bot")
	want := finishRealPath(onDisk)
	if strings.HasPrefix(want, `\\?\`) || !filepath.IsAbs(want) {
		t.Fatalf("finishRealPath(%q) = %q, want a plain absolute path", onDisk, want)
	}
	if !strings.EqualFold(want, onDisk) {
		t.Fatalf("finishRealPath(%q) = %q, want the same file", onDisk, want)
	}

	junction := filepath.Join(f.base, "junction-to-proj")
	openAbsJunction(t, junction, f.root)

	cases := map[string]string{
		"lower case":     strings.ToLower(onDisk),
		"upper case":     strings.ToUpper(onDisk),
		"through a link": filepath.Join(junction, "Sub", "Flow.bot"),
		"the junction":   junction,
	}
	if short := openAbsShortPath(f.abs("Sub")); short != "" && !strings.EqualFold(short, f.abs("Sub")) {
		cases["8.3 names"] = filepath.Join(short, "Flow.bot")
	} else {
		t.Log("8.3 case skipped: the volume has no 8.3 names")
	}
	for name, in := range cases {
		got := finishRealPath(in)
		wantFor := want
		if name == "the junction" {
			wantFor = finishRealPath(f.root)
		}
		if got != wantFor {
			t.Errorf("%s: finishRealPath(%q) = %q, want %q", name, in, got, wantFor)
		}
	}
}

// A junction inside the project onto a folder outside it is named by the
// folder it stands for, so it is judged outside.
func TestFinishRealPath_JunctionToAnotherFolderIsNamedByTheTarget(t *testing.T) {
	f := newOpenAbsFixture(t)
	junction := f.abs("JunctionOut")
	openAbsJunction(t, junction, f.outside)
	got := finishRealPath(filepath.Join(junction, "Out.bot"))
	if want := finishRealPath(filepath.Join(f.outside, "Out.bot")); got != want {
		t.Errorf("through the junction: %q, want %q", got, want)
	}
}

// A path the system cannot open is answered as it came, and the extended
// spelling is not normalised (ST-2.18).
func TestFinishRealPath_MissingAndExtendedPathsStayAsTheyCame(t *testing.T) {
	f := newOpenAbsFixture(t)
	missing := f.abs("Sub/Missing.bot")
	if got := finishRealPath(missing); got != missing {
		t.Errorf("missing: %q, want %q", got, missing)
	}
	ext := `\\?\` + f.abs("Sub/Flow.bot")
	if got := finishRealPath(ext); got != ext {
		t.Errorf("extended: %q, want %q", got, ext)
	}
}

// A junction in the middle of a path is followed by the containment check too,
// for a root lying under one and for a file that does not exist yet (a Save):
// the verdict is by the folder the junction stands for, not a resolve failure.
func TestSafePathWithin_FollowsAJunctionInTheMiddleOfThePath(t *testing.T) {
	f := newOpenAbsFixture(t)
	toBase := filepath.Join(f.base, "junction-to-base")
	openAbsJunction(t, toBase, f.base)
	root := filepath.Join(toBase, filepath.Base(f.root))
	want := filepath.Join(finishRealPath(f.root), "Sub", "New.bot")
	if got, err := safePathWithin(root, "Sub/New.bot"); err != nil || got != want {
		t.Errorf("root under a junction: %q, %v; want %q", got, err, want)
	}

	openAbsJunction(t, f.abs("JunctionOut"), f.outside)
	if got, err := safePathWithin(f.root, "JunctionOut/New.bot"); !errors.Is(err, errPathEscapes) {
		t.Errorf("new file through a junction out of the project: %q, %v; want errPathEscapes", got, err)
	}
}
