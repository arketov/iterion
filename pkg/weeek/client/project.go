package client

import (
	"context"
	"errors"
	"sync"
)

// ProjectOutcome tells what a project snapshot found.
type ProjectOutcome int

const (
	// ProjectOK: the project is in the list; boards are filled.
	ProjectOK ProjectOutcome = iota
	// ProjectMissing: the project list was read and the project is not in it
	// (an outcome, not an error).
	ProjectMissing
)

// BoardSnapshot is one board of a project snapshot: read (columns and the
// full task list) or not read (the reason). A partial task list of one board
// is never given.
type BoardSnapshot struct {
	Board Board
	// Read is true when the columns and the whole task list were read.
	Read    bool
	Columns []Column
	Tasks   []Task
	Skipped []SkippedTask
	// Err is why the board was not read: the class of the error and the call.
	// Nil when Read.
	Err *Error
}

// ProjectSnapshot is the result of one read of a project for a pass (client
// spec, "Снимок проекта"). A task on several boards is in the list of every
// board with its column on that board; the merge by task is part 6.
type ProjectSnapshot struct {
	Outcome     ProjectOutcome
	ProjectName string
	Boards      []BoardSnapshot
	// Tags are the tags of the workspace; TagsRead tells whether they were
	// read (false also when the caller did not ask). TagsErr is why they were
	// not.
	Tags     []Tag
	TagsRead bool
	TagsErr  *Error
}

// TaskPage is one page of the task list of a board.
type TaskPage struct {
	Tasks   []Task
	Skipped []SkippedTask
	// Items is the number of entries the page held: the next offset is the
	// previous one plus it.
	Items   int
	HasMore bool
}

// Reader is the set of reads a project snapshot is built from. The client and
// the in-memory twin implement it, so the order of the reads, the isolation of
// a board and the rule of the walk are one piece of code (ReadProject).
type Reader interface {
	Projects(ctx context.Context) ([]Project, error)
	Boards(ctx context.Context, projectID int64) ([]Board, error)
	Columns(ctx context.Context, boardID int64) ([]Column, error)
	// TaskPage reads one page of the task list of a board (call 5).
	TaskPage(ctx context.Context, boardID int64, offset, perPage int) (TaskPage, error)
	Tags(ctx context.Context) ([]Tag, error)
	// PageSize is the size of a page.
	PageSize() int
	// Latched is the error of the level "binding" or "pass" that stopped the
	// reader, nil while it works.
	Latched() error
}

// WalkTasks reads the tasks of a board page by page. The result is the full
// list or an error and no tasks. The next offset is the previous one plus the
// number of entries the page really held; a page that announces more and
// brings no task not seen before ends the walk with a contract violation, which
// keeps every walk finite. The same id on two pages is one task, the later
// copy winning.
func WalkTasks(ctx context.Context, r Reader, boardID int64) ([]Task, []SkippedTask, error) {
	var (
		tasks   []Task
		skipped []SkippedTask
		index   = map[int64]int{}
		seen    = map[int64]bool{}
		offset  int
	)
	for {
		page, err := r.TaskPage(ctx, boardID, offset, r.PageSize())
		if err != nil {
			return nil, nil, err
		}
		fresh := false
		for _, sk := range page.Skipped {
			skipped = append(skipped, sk)
			if sk.ID != 0 && !seen[sk.ID] {
				seen[sk.ID], fresh = true, true
			}
		}
		for _, t := range page.Tasks {
			if i, dup := index[t.ID]; dup {
				tasks[i] = t
				continue
			}
			index[t.ID], seen[t.ID], fresh = len(tasks), true, true
			tasks = append(tasks, t)
		}
		if !page.HasMore {
			return tasks, skipped, nil
		}
		if !fresh {
			e := &Error{Class: ClassContractViolation, Call: "GET " + pathTasks,
				Reason: "a page announces more and brings no task not seen before"}
			ApplyLevel(ScopeBoardRead, e)
			return nil, nil, e
		}
		offset += page.Items
	}
}

// ReadProject reads a project for a pass: the project list, the board list of
// the project, for every board in the order of the list its columns and then
// its task pages, and at the end the tag list when withTags is set. The cost
// is the formula of NFT-1.
//
// A project that is not in a successfully read list is an outcome. A board
// that cannot be read (an error of the level "board" or "task") is a board
// "not read" with its reason and the rest goes on; the tag list that cannot be
// read (level "tags") is "tags not read". An error of the level "binding" or
// "pass" anywhere is the result and nothing else: the boards already read are
// not given, because the pass ends. With concurrency above 1 the boards are
// read in parallel (the pages of one board stay sequential); the result does
// not depend on it.
func ReadProject(ctx context.Context, r Reader, projectID int64, withTags bool, concurrency int) (ProjectSnapshot, error) {
	projects, err := r.Projects(ctx)
	if err != nil {
		return ProjectSnapshot{}, err
	}
	var snap ProjectSnapshot
	found := false
	for _, p := range projects {
		if p.ID == projectID {
			found, snap.ProjectName = true, p.Name
			break
		}
	}
	if !found {
		return ProjectSnapshot{Outcome: ProjectMissing}, nil
	}
	boards, err := r.Boards(ctx, projectID)
	if err != nil {
		return ProjectSnapshot{}, err
	}
	snap.Outcome = ProjectOK
	snap.Boards = make([]BoardSnapshot, len(boards))

	if concurrency <= 1 || len(boards) <= 1 {
		for i, b := range boards {
			bs, fatal := readBoard(ctx, r, b)
			if fatal != nil {
				return ProjectSnapshot{}, preferLatched(r, fatal)
			}
			snap.Boards[i] = bs
		}
	} else {
		var (
			wg    sync.WaitGroup
			mu    sync.Mutex
			first error
		)
		for i, b := range boards {
			wg.Add(1)
			go func() {
				defer wg.Done()
				bs, fatal := readBoard(ctx, r, b)
				if fatal != nil {
					// The requests already in flight are waited for, not
					// cancelled: of several 429 answers the error carries the
					// largest hint. The reader refuses to start a new request.
					mu.Lock()
					if first == nil {
						first = fatal
					}
					mu.Unlock()
					return
				}
				snap.Boards[i] = bs
			}()
		}
		wg.Wait()
		if first != nil {
			return ProjectSnapshot{}, preferLatched(r, first)
		}
	}

	if withTags {
		tags, err := r.Tags(ctx)
		switch {
		case err == nil:
			snap.Tags, snap.TagsRead = tags, true
		case LevelOf(err) == LevelTags:
			var ce *Error
			errors.As(err, &ce)
			snap.TagsErr = ce
		default:
			return ProjectSnapshot{}, err
		}
	}
	return snap, nil
}

// preferLatched returns the error that stopped the reader when there is one
// (it carries the largest hint of several 429 answers), else err.
func preferLatched(r Reader, err error) error {
	if l := r.Latched(); l != nil {
		return l
	}
	return err
}

// readBoard reads the columns and the full task list of one board. The second
// result is the error that ends the whole read (the level "binding" or
// "pass", a cancellation, an error that is not a client Error).
func readBoard(ctx context.Context, r Reader, b Board) (BoardSnapshot, error) {
	bs := BoardSnapshot{Board: b}
	fail := func(err error) (BoardSnapshot, error) {
		var ce *Error
		switch LevelOf(err) {
		case LevelBoard, LevelTask:
			if errors.As(err, &ce) {
				bs.Err = ce
				return bs, nil
			}
		}
		return bs, err
	}
	cols, err := r.Columns(ctx, b.ID)
	if err != nil {
		return fail(err)
	}
	tasks, skipped, err := WalkTasks(ctx, r, b.ID)
	if err != nil {
		return fail(err)
	}
	bs.Read, bs.Columns, bs.Tasks, bs.Skipped = true, cols, tasks, skipped
	return bs, nil
}
