package delegate

import (
	"errors"
	"testing"
	"time"

	"github.com/arketov/iterion/pkg/backend/delegate/claudesdk"
	"github.com/arketov/iterion/pkg/usagecap"
)

func rateLimitEventOf(status, window string, resetsAt *int64) *claudesdk.RateLimitEvent {
	return &claudesdk.RateLimitEvent{Info: claudesdk.RateLimitInfo{Status: status, RateLimitType: window, ResetsAt: resetsAt}}
}

func strp(s string) *string { return &s }

// A session the usage window cut off may end with exit 0 and an EMPTY result:
// the text guards see nothing, so the rejected rate_limit_event is the only
// evidence. It must type the session as a usage-window refusal.
func TestUsageWindowCut(t *testing.T) {
	resets := time.Now().Add(3 * time.Hour).Unix()
	schema := []byte(`{"type":"object"}`)
	refused := func() sessionMeta {
		var m sessionMeta
		m.noteRateLimit(rateLimitEventOf(usagecap.StatusRejected, "five_hour", &resets))
		return m
	}

	cases := []struct {
		name    string
		rm      *claudesdk.ResultMessage
		meta    sessionMeta
		schema  []byte
		wantCut bool
	}{
		{"no refusal seen", &claudesdk.ResultMessage{Result: strp("")}, sessionMeta{}, schema, false},
		{"refusal, schema, empty result", &claudesdk.ResultMessage{Result: strp("")}, refused(), schema, true},
		{"refusal, schema, nil result", &claudesdk.ResultMessage{}, refused(), schema, true},
		{"refusal, schema, structured output answered (overage)", &claudesdk.ResultMessage{Result: strp(""), StructuredOutput: map[string]any{"a": "x"}}, refused(), schema, false},
		{"refusal, no schema, text answered", &claudesdk.ResultMessage{Result: strp("done")}, refused(), nil, false},
		{"refusal, no schema, empty text", &claudesdk.ResultMessage{Result: strp("  ")}, refused(), nil, true},
		{"refusal, error-flagged result with text", &claudesdk.ResultMessage{IsError: true, Result: strp("something")}, refused(), nil, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := usageWindowCut(tc.rm, tc.meta, tc.schema)
			if !tc.wantCut {
				if err != nil {
					t.Fatalf("usageWindowCut = %v, want nil", err)
				}
				return
			}
			if err == nil {
				t.Fatal("usageWindowCut = nil, want a usage-window refusal")
			}
			var rl *ErrRateLimited
			if !errors.As(error(err), &rl) || rl.Kind != RateLimitKindUsageWindow {
				t.Fatalf("err = %#v, want ErrRateLimited{Kind: usage_window}", err)
			}
			if rl.Provider != BackendClaudeCode {
				t.Errorf("Provider = %q, want %q", rl.Provider, BackendClaudeCode)
			}
			if want := time.Unix(resets, 0).UTC(); !rl.ResetAt.Equal(want) {
				t.Errorf("ResetAt = %v, want %v", rl.ResetAt, want)
			}
		})
	}
}

func TestSessionMetaNoteRateLimit(t *testing.T) {
	var m sessionMeta
	m.noteRateLimit(nil)
	if m.rateLimitRefusal != nil {
		t.Fatal("a nil event must record nothing")
	}
	m.noteRateLimit(rateLimitEventOf(usagecap.StatusRejected, "", nil))
	if m.rateLimitRefusal == nil {
		t.Fatal("a rejected event without a window must still be recorded")
	}
	m.noteRateLimit(rateLimitEventOf(usagecap.StatusRejected, "five_hour", nil))
	if m.rateLimitRefusal == nil || m.rateLimitRefusal.Window != "five_hour" {
		t.Fatalf("refusal = %+v, want the five_hour one", m.rateLimitRefusal)
	}
	m.noteRateLimit(rateLimitEventOf(usagecap.StatusAllowed, "seven_day", nil))
	if m.rateLimitRefusal == nil {
		t.Fatal("an allowed event of ANOTHER window must not withdraw the refusal")
	}
	m.noteRateLimit(rateLimitEventOf(usagecap.StatusAllowed, "five_hour", nil))
	if m.rateLimitRefusal != nil {
		t.Fatal("an allowed event of the same window must withdraw the refusal")
	}
}
