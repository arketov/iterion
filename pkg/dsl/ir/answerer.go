package ir

import (
	"time"

	"github.com/arketov/iterion/pkg/dsl/types"
)

// The answerer's controls — the five properties that tune an llm /
// llm_or_human interaction. The IR keeps what each node and the workflow
// wrote, unfolded; AnswererSettings is the one rule that reads them.
type (
	InteractionContext = types.InteractionContext
	AskChannelPolicy   = types.AskChannelPolicy
	AnswererControls   = types.AnswererControls
)

const (
	InteractionContextNone   = types.InteractionContextNone
	InteractionContextDigest = types.InteractionContextDigest
	InteractionContextAgent  = types.InteractionContextAgent

	AskChannelFail = types.AskChannelFail
	AskChannelWarn = types.AskChannelWarn
)

// The values that apply when neither the node nor the workflow writes one.
// interaction_context defaults to none and on_ask_channel_missing to fail,
// their zero values.
const (
	DefaultInteractionMaxDepth   = 5
	DefaultInteractionMaxCostUSD = 0.50
	DefaultInteractionTimeout    = 180 * time.Second
)

// AnswererSettings is the effective value of the answerer's controls for one
// node. A zero MaxDepth, MaxCostUSD or Timeout means no ceiling.
type AnswererSettings struct {
	Context             InteractionContext
	MaxDepth            int
	MaxCostUSD          float64
	Timeout             time.Duration
	OnAskChannelMissing AskChannelPolicy
}

// AnswererSettings returns the effective controls of node n: the node's own
// value, else the workflow's, else the default. Presence decides, not the
// content: a written 0 lifts a ceiling the workflow set, and a written
// `interaction_context: none` overrides the workflow's `agent`. Every reader
// goes through here; reading AnswererControls of a node or of the workflow
// beside it would let two readers disagree on the override.
//
// The effective interaction mode is not decided here: the compiler folds the
// workflow's default into the node's Interaction (NodeInteraction).
func (w *Workflow) AnswererSettings(n Node) AnswererSettings {
	own, def := nodeAnswererControls(n), w.Answerer
	s := AnswererSettings{
		MaxDepth:   DefaultInteractionMaxDepth,
		MaxCostUSD: DefaultInteractionMaxCostUSD,
		Timeout:    DefaultInteractionTimeout,
	}
	if v := written(own.InteractionContext, def.InteractionContext); v != nil {
		s.Context = *v
	}
	if v := written(own.InteractionMaxDepth, def.InteractionMaxDepth); v != nil {
		s.MaxDepth = *v
	}
	if v := written(own.InteractionMaxCostUSD, def.InteractionMaxCostUSD); v != nil {
		s.MaxCostUSD = *v
	}
	if v := written(own.InteractionTimeout, def.InteractionTimeout); v != nil {
		// A value that is no non-negative duration refused the compile
		// (C122); the default stays, so no ceiling is lifted by a typo.
		if d, err := time.ParseDuration(*v); err == nil && d >= 0 {
			s.Timeout = d
		}
	}
	if v := written(own.OnAskChannelMissing, def.OnAskChannelMissing); v != nil {
		s.OnAskChannelMissing = *v
	}
	return s
}

// written is the node's value when it wrote one, else the workflow's.
func written[T any](node, workflow *T) *T {
	if node != nil {
		return node
	}
	return workflow
}

// nodeAnswererControls is what node n itself wrote; nothing for a kind that
// takes none of the controls.
func nodeAnswererControls(n Node) AnswererControls {
	switch n := n.(type) {
	case LLMNode:
		return n.GetInteractionFields().Answerer
	case *HumanNode:
		return n.Answerer
	}
	return AnswererControls{}
}
