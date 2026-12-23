package ops

import (
	"context"
	"errors"

	"github.com/arketov/iterion/pkg/weeek/binding"
)

// The states a binding was in before an enable or a disable, for the audit
// line of the action.
const (
	WasDisabled  = "disabled"
	WasEnabled   = "enabled"
	WasSuspended = "suspended"
)

// Switched says what an enable or a disable found and whether it changed
// anything: a repeated call is a change of nothing and writes no audit line.
type Switched struct {
	// Was is disabled, enabled or suspended.
	Was string
	// Reason is the suspension of the binding when Was is suspended.
	Reason string
	// Changed is false when the binding was already in the asked state.
	Changed bool
}

func wasOf(b binding.Binding) Switched {
	switch {
	case b.Suspended():
		return Switched{Was: WasSuspended, Reason: string(b.SuspendedReason)}
	case b.Enabled:
		return Switched{Was: WasEnabled}
	}
	return Switched{Was: WasDisabled}
}

// Enable turns the binding on and resumes it from any suspension (R8): the
// failure state is erased and the next tick takes it. Enabling an enabled
// binding changes nothing, in particular it does not reset the streak or the
// pause: an immediate attempt is a disable and an enable. WEEEK is not asked
// anything. binding.ErrNotFound when there is no binding.
func (o *Ops) Enable(ctx context.Context, key string) (WeeekState, Switched, error) {
	ctx, cancel := o.scope(ctx, key, false)
	defer cancel()
	prev, err := o.d.Bindings.Get(ctx, key)
	if err != nil {
		return WeeekState{}, Switched{}, err
	}
	sw := wasOf(prev)
	sw.Changed = sw.Was != WasEnabled
	b, err := o.d.Bindings.Enable(ctx, key)
	if err != nil {
		return WeeekState{}, Switched{}, err
	}
	return o.document(ctx, key, &b), sw, nil
}

// Disable turns the binding off (R9): the suspension, the streak, the pause
// and the unconfirmed writes are erased; the result, the last error and the
// degradation stay as history. A pass that is running reaches its end. Cards
// and links stay. Disabling a disabled binding changes nothing.
func (o *Ops) Disable(ctx context.Context, key string) (WeeekState, Switched, error) {
	ctx, cancel := o.scope(ctx, key, false)
	defer cancel()
	prev, err := o.d.Bindings.Get(ctx, key)
	if err != nil {
		return WeeekState{}, Switched{}, err
	}
	sw := wasOf(prev)
	sw.Changed = sw.Was != WasDisabled
	b, err := o.d.Bindings.Disable(ctx, key)
	if err != nil {
		return WeeekState{}, Switched{}, err
	}
	return o.document(ctx, key, &b), sw, nil
}

// Deleted says what a delete removed; a delete that found nothing to remove
// is still a success (R10).
type Deleted struct {
	Token   bool
	Binding bool
}

// Delete removes the token and then the binding (R10), in that order: the
// reverse could leave a sealed secret with no binding and no owner. It applies
// when only the token is set, when only the binding is, and when neither is;
// repeating it is harmless. A failure between the two leaves a binding with no
// token (its passes end with the error token_not_set); repeating the delete
// finishes the job. Cards and links are not touched.
func (o *Ops) Delete(ctx context.Context, key string) (Deleted, error) {
	var out Deleted
	ctx, cancel := o.scope(ctx, key, false)
	defer cancel()
	tm, err := o.tokens(key)
	if err != nil {
		return out, err
	}
	set, err := tm.IsSet(ctx)
	if err != nil {
		return out, err
	}
	if err := tm.Delete(ctx); err != nil {
		return out, err
	}
	out.Token = set
	switch err := o.d.Bindings.Delete(ctx, key); {
	case err == nil:
		out.Binding = true
	case errors.Is(err, binding.ErrNotFound):
	default:
		return out, err
	}
	return out, nil
}
