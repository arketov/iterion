package ops

import (
	"context"
	"errors"

	"github.com/arketov/iterion/pkg/weeek/binding"
	"github.com/arketov/iterion/pkg/weeek/client"
	"github.com/arketov/iterion/pkg/weeek/token"
)

// TokenSaved says what saving the token did besides writing it: it replaced
// one that was there, and it lifted the suspension "token" of the binding. The
// audit line of the action carries both.
type TokenSaved struct {
	Replaced bool
	Resumed  bool
}

// SetToken enters or replaces the token (R2): the form of the value is checked
// without the network, the value is read against WEEEK (the workspace), and
// only an accepted value is written, sealed; then the suspension "token" of
// the binding is lifted. The candidate lives in the memory of this call only.
// On any failure before the write nothing is written and the previous token
// stays; a failure after it may leave the token saved and the suspension up
// (the operator reads the state and repeats the call: it is idempotent).
//
// createdBy is the operator who saves (empty locally).
func (o *Ops) SetToken(ctx context.Context, key, value, createdBy string) (WeeekState, TokenSaved, error) {
	var saved TokenSaved
	o.redactor.Add(value)
	if err := token.ValidateShape(value); err != nil {
		return WeeekState{}, saved, err
	}
	tm, err := o.tokens(key)
	if err != nil {
		return WeeekState{}, saved, err
	}
	ctx, cancel := o.scope(ctx, key, true)
	defer cancel()

	cl := o.newClient(nil)
	defer closeClient(cl)
	if _, err := cl.CheckToken(ctx, value); err != nil {
		return WeeekState{}, saved, o.deadline(ctx, err)
	}

	was, err := tm.IsSet(ctx)
	if err != nil {
		return WeeekState{}, saved, err
	}
	saved.Replaced = was
	if err := tm.Save(ctx, token.SaveInput{Value: value, APIHost: o.apiHost(), CreatedBy: createdBy}); err != nil {
		return WeeekState{}, saved, err
	}
	// A save that was accepted must finish: the second write is not cut by the
	// budget of the check.
	rest, stop := o.scope(context.WithoutCancel(ctx), key, false)
	defer stop()
	b, applied, err := o.d.Bindings.ClearSuspension(rest, key, binding.SuspendedToken)
	switch {
	case err == nil:
		saved.Resumed = applied
		return o.document(rest, key, &b), saved, nil
	case errors.Is(err, binding.ErrNotFound):
		// The token waits for a binding (ОВ-2.2).
		return o.document(rest, key, nil), saved, nil
	}
	return WeeekState{}, saved, err
}

// deadline turns the end of the budget of the request into the error of an
// unavailable WEEEK (a cancelled client already is one); any other error
// stays as it is.
func (o *Ops) deadline(ctx context.Context, err error) error {
	if errors.Is(err, context.DeadlineExceeded) && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return &client.Error{Class: client.ClassUnavailable, Reason: "the request of the operator ran out of time"}
	}
	return err
}

// reader runs fn with a client over the saved token of the key, inside the
// budget of one request.
func (o *Ops) reader(ctx context.Context, key string, fn func(ctx context.Context, cl client.API) error) error {
	tm, err := o.tokens(key)
	if err != nil {
		return err
	}
	ctx, cancel := o.scope(ctx, key, true)
	defer cancel()
	cl := o.newClient(tm)
	defer closeClient(cl)
	return o.deadline(ctx, fn(ctx, cl))
}

// Projects lists the projects of the saved token (R3). Every call reads WEEEK;
// there is no cache.
func (o *Ops) Projects(ctx context.Context, key string) (out []client.Project, err error) {
	err = o.reader(ctx, key, func(ctx context.Context, cl client.API) (err error) {
		out, err = cl.Projects(ctx)
		return err
	})
	return out, err
}

// Boards lists the boards of a project (R4).
func (o *Ops) Boards(ctx context.Context, key string, projectID int64) (out []client.Board, err error) {
	err = o.reader(ctx, key, func(ctx context.Context, cl client.API) (err error) {
		out, err = cl.Boards(ctx, projectID)
		return err
	})
	return out, err
}

// Columns lists the columns of a board (R5).
func (o *Ops) Columns(ctx context.Context, key string, boardID int64) (out []client.Column, err error) {
	err = o.reader(ctx, key, func(ctx context.Context, cl client.API) (err error) {
		out, err = cl.Columns(ctx, boardID)
		return err
	})
	return out, err
}
