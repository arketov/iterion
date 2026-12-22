package reconcile

import (
	"context"
	"errors"
	"fmt"

	"github.com/arketov/iterion/pkg/weeek/client"
)

// Stage B of the execution (step P8; status-sync spec, "Проекция карточки в
// WEEEK"; architecture spec, "Этапы исполнения"): the cards whose plan writes
// to WEEEK. Per card, by ascending task: the writes in the order that keeps the
// task from being "completed" in a column the card does not belong to (the
// flag is set last and cleared first), the one confirming read of what was
// written, and only then the part the plan carries to the native board: the
// forced done of a reopened card (С-2 then С-1), the link with the confirmed
// values and the refusal block. Nothing of it is advanced before the read
// confirms the write.

// RunStageB is the executor of stage B. The first error of the client ends the
// pass: the card is counted into `errors`, its link is not advanced and the
// cards after it are left to the next pass.
func RunStageB(ctx context.Context, p *Pass, items []*Item) error {
	for _, it := range items {
		if err := runStageB(ctx, p, it); err != nil {
			return err
		}
	}
	return nil
}

// UnconfirmedKey is the key of "the same write" (status-sync spec,
// "Неподтверждённая запись"): the task, the column written (`-` when the column
// was not written) and the flag written (`1` set, `0` cleared, `-` not
// written), for example `5001:304:1`.
func UnconfirmedKey(task int64, w Projection) string {
	col, flag := "-", "-"
	if w.Column != 0 {
		col = fmt.Sprint(w.Column)
	}
	switch w.Flag {
	case FlagSet:
		flag = "1"
	case FlagClear:
		flag = "0"
	}
	return fmt.Sprintf("%d:%s:%s", task, col, flag)
}

// runStageB carries out one card of stage B.
func runStageB(ctx context.Context, p *Pass, it *Item) error {
	w := it.Write
	key := UnconfirmedKey(it.TaskID, w)

	// fail counts the card into `errors` and hands the error up; the end of the
	// context is the deadline or the stop of the server, not a failure of the
	// card, and is left to the core.
	fail := func(err error) error {
		if isContextEnd(err) || errors.Is(err, ErrDeadline) || ctx.Err() != nil {
			return err
		}
		var ce *client.Error
		if errors.As(err, &ce) && ce.Class == client.ClassWriteUnconfirmed {
			p.UnconfirmedKey = key
		}
		p.Stats.add(BucketErrors, "")
		p.EndedOnCard = true
		return err
	}
	write := func(do func() error) error {
		if err := mayWrite(ctx, p); err != nil {
			return err
		}
		if err := do(); err != nil {
			return fail(err)
		}
		return nil
	}
	moveColumn := func() error {
		if w.Column == 0 {
			return nil
		}
		return write(func() error { return p.WEEEK.MoveToColumn(ctx, it.TaskID, w.Column) })
	}
	setFlag := func() error {
		switch w.Flag {
		case FlagSet:
			return write(func() error { return p.WEEEK.Complete(ctx, it.TaskID) })
		case FlagClear:
			return write(func() error { return p.WEEEK.Uncomplete(ctx, it.TaskID) })
		}
		return nil
	}

	// The order: the flag is set last and cleared first.
	first, second := moveColumn, setFlag
	if w.Flag == FlagClear {
		first, second = setFlag, moveColumn
	}
	if err := first(); err != nil {
		return err
	}
	if err := second(); err != nil {
		return err
	}

	// The one confirming read, expecting only what was written.
	expect := client.Expect{Column: w.Column}
	switch w.Flag {
	case FlagSet:
		v := true
		expect.Completed = &v
	case FlagClear:
		v := false
		expect.Completed = &v
	}
	if err := mayWrite(ctx, p); err != nil {
		return err
	}
	conf, err := p.WEEEK.Confirm(ctx, it.TaskID, p.Ref.BoardID, expect)
	if err != nil {
		return fail(err)
	}
	// Confirmed (or the task is gone): a counter of unconfirmed writes with
	// this key is over.
	p.Confirmed = append(p.Confirmed, key)
	if conf.Gone {
		// The task was deleted while the pass worked: it is skipped as a
		// deleted one; the card and the link stay as they were (ФТ-11).
		return nil
	}

	// What the plan carries to the native board after the write: the move of a
	// reopened card to done, the link with the values after the write, the
	// refusal. It is the same carrying out as stage A's.
	return runStageA(ctx, p, it)
}
