package client

import (
	"context"
	"errors"
)

// Level is the level of a failure: how much of the pass it takes down (client
// spec, "Уровни"; concept, "Четыре уровня отказа"). The client decides it from
// the class and the kind of call and puts it into the error; the pass does not
// derive it again.
type Level string

const (
	// LevelBinding: the binding is suspended (401, 403 or 404 where nothing
	// else can be read).
	LevelBinding Level = "binding"
	// LevelPass: the pass ends (429, a failed list of projects or boards, a
	// misconfiguration).
	LevelPass Level = "pass"
	// LevelBoard: one board is not read; the rest of the project is.
	LevelBoard Level = "board"
	// LevelTask: one task is not read or written; the rest goes on.
	LevelTask Level = "task"
	// LevelTags: the list of tags is not read; every decision that needs tags
	// is skipped, the rest goes on.
	LevelTags Level = "tags"
	// LevelScreen: the call serves the settings screen; the error goes back to
	// the operator.
	LevelScreen Level = "screen"
)

// Latches reports whether an error of this level stops the client: the latch
// of the first error is only for the two upper levels.
func (l Level) Latches() bool { return l == LevelBinding || l == LevelPass }

// Scope is the kind of call the table of levels is read by.
type Scope int

const (
	// ScopeProjects: the list of projects.
	ScopeProjects Scope = iota
	// ScopeBoards: the list of boards of a project.
	ScopeBoards
	// ScopeBoardRead: the columns and the task pages of one board.
	ScopeBoardRead
	// ScopeTags: the list of tags.
	ScopeTags
	// ScopeTask: a read or a write of one task, the comments of a task.
	ScopeTask
	// ScopeScreen: the token check, the profile and the members.
	ScopeScreen
)

// LevelFor is the table "класс × вид вызова" of the client spec ("Уровни").
// A misconfiguration is a pass-level failure on any call.
func LevelFor(s Scope, e *Error) Level {
	switch {
	case e.Class == ClassMisconfigured:
		return LevelPass
	case e.Class == ClassContractUnconfirmed:
		return LevelTask
	case s == ScopeScreen:
		return LevelScreen
	case e.Class == ClassTokenRejected:
		return LevelBinding
	case e.Class == ClassRateLimited:
		return LevelPass
	case e.Class == ClassForbidden:
		switch s {
		case ScopeProjects, ScopeBoards, ScopeTags:
			return LevelBinding
		case ScopeBoardRead:
			return LevelBoard
		}
		return LevelTask
	case e.Status == 404:
		switch s {
		case ScopeProjects:
			return LevelPass
		case ScopeBoards:
			return LevelBinding
		case ScopeBoardRead:
			return LevelBoard
		case ScopeTags:
			return LevelTags
		}
		return LevelTask
	}
	switch s {
	case ScopeProjects, ScopeBoards:
		return LevelPass
	case ScopeBoardRead:
		return LevelBoard
	case ScopeTags:
		return LevelTags
	}
	return LevelTask
}

// ApplyLevel sets the level of an error by the kind of call that produced it
// and returns the error; an error of the in-memory twin goes through it too.
func ApplyLevel(s Scope, e *Error) *Error {
	if e.Level == "" {
		e.Level = LevelFor(s, e)
	}
	return e
}

// LevelOf returns the level of an error: that of a client Error; the pass for
// an error that did not come from a call (a failure to open the token);
// empty for a cancellation of the context and for nil.
func LevelOf(err error) Level {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return ""
	}
	var ce *Error
	if errors.As(err, &ce) {
		if ce.Level == "" {
			return LevelPass
		}
		return ce.Level
	}
	return LevelPass
}
