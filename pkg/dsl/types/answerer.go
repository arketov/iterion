package types

// ---------------------------------------------------------------------------
// Answerer controls — the five properties of the llm / llm_or_human answerer
// ---------------------------------------------------------------------------

// InteractionContext is what the answerer of an llm / llm_or_human
// interaction is given to answer with (`interaction_context:`).
type InteractionContext int

const (
	InteractionContextNone   InteractionContext = iota // the questions and the system prompt (default)
	InteractionContextDigest                           // plus the node's task and the tail of its history
	InteractionContextAgent                            // plus read-only tools and a fork of the node's session
)

func (c InteractionContext) String() string {
	switch c {
	case InteractionContextNone:
		return "none"
	case InteractionContextDigest:
		return "digest"
	case InteractionContextAgent:
		return "agent"
	default:
		return "unknown"
	}
}

// AskChannelPolicy is what a node does when its native ask_user channel is
// unavailable and its own text names ask_user (`on_ask_channel_missing:`).
type AskChannelPolicy int

const (
	AskChannelFail AskChannelPolicy = iota // end the node with a typed error (default)
	AskChannelWarn                         // let the node run
)

func (p AskChannelPolicy) String() string {
	switch p {
	case AskChannelFail:
		return "fail"
	case AskChannelWarn:
		return "warn"
	default:
		return "unknown"
	}
}

// AnswererControls holds the answerer's five properties as one declaration —
// a node or the workflow — wrote them. A nil field was not written; a written
// zero is a value and lifts its ceiling. The effective value of a node is
// decided by one rule in the IR (ir.Workflow.AnswererSettings): no reader
// takes a field from here directly.
type AnswererControls struct {
	InteractionContext    *InteractionContext
	InteractionMaxDepth   *int
	InteractionMaxCostUSD *float64
	InteractionTimeout    *string // a Go duration as written; checked at compile (C122)
	OnAskChannelMissing   *AskChannelPolicy
}
