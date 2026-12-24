package runtime

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/arketov/iterion/pkg/backend/model"
	"github.com/arketov/iterion/pkg/store"
)

// The cost and time ceilings of one answer (interaction_max_cost_usd,
// interaction_timeout). They are enforced here, around the answerer seam, for
// every backend: a strategy behind the seam keeps no count of its own.

var (
	errAnswerCostCeiling = errors.New("the answer passed interaction_max_cost_usd")
	errAnswerTimeCeiling = errors.New("the answer passed interaction_timeout")
)

// AnswererTimer runs expire once d has passed. The returned stop reports
// whether it kept expire from running.
type AnswererTimer func(d time.Duration, expire func()) (stop func() bool)

// WithAnswererTimer sets the timer interaction_timeout is enforced with; the
// process's monotonic timer otherwise.
func WithAnswererTimer(timer AnswererTimer) EngineOption {
	return func(e *Engine) { e.answererTimer = timer }
}

func (e *Engine) startAnswererTimer(d time.Duration, expire func()) (stop func() bool) {
	if e.answererTimer != nil {
		return e.answererTimer(d, expire)
	}
	return time.AfterFunc(d, expire).Stop
}

// answerWithinCeilings runs the answerer under the ceilings the request
// carries; 0 is none. An answer that passed one comes back as
// AnswerLimitExceeded, naming the ceiling seen first, with its bill and without
// its answers. A run that is being stopped is the caller's to recognise on ctx,
// before it reads the outcome.
func (e *Engine) answerWithinCeilings(ctx context.Context, answerer model.Answerer, req model.AnswerRequest) model.AnswerResult {
	if req.MaxCostUSD <= 0 && req.Timeout <= 0 {
		return answerer.Answer(ctx, req)
	}
	callCtx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)

	if req.MaxCostUSD > 0 {
		var mu sync.Mutex
		var spent float64
		next := req.OnCall
		req.OnCall = func(call model.AnswerCall) {
			if next != nil {
				next(call)
			}
			mu.Lock()
			spent += call.CostUSD
			over := spent > req.MaxCostUSD
			mu.Unlock()
			// A cost known only once the call has ended stops nothing; the
			// total is compared below.
			if over && !call.AfterReturn {
				cancel(errAnswerCostCeiling)
			}
		}
	}
	stop := func() bool { return true }
	if req.Timeout > 0 {
		stop = e.startAnswererTimer(req.Timeout, func() { cancel(errAnswerTimeCeiling) })
	}

	result := answerer.Answer(callCtx, req)
	if !stop() {
		// The timer had run out when the call returned, whether or not its
		// cancellation got there first.
		cancel(errAnswerTimeCeiling)
	}

	reason := ""
	switch cause := context.Cause(callCtx); {
	case errors.Is(cause, errAnswerCostCeiling):
		reason = store.HandoffLimitCost
	case errors.Is(cause, errAnswerTimeCeiling):
		reason = store.HandoffLimitTimeout
	case result.Outcome != model.AnswerFailed && req.MaxCostUSD > 0 && result.CostUSD() > req.MaxCostUSD:
		reason = store.HandoffLimitCost
	}
	if reason != "" {
		result.Outcome, result.HandoffReason = model.AnswerLimitExceeded, reason
		result.Answers, result.Err = nil, nil
	}
	return result
}
