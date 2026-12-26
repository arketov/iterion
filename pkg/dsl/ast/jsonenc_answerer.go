package ast

import "fmt"

var interactionContextToStr = map[InteractionContext]string{
	InteractionContextNone:   "none",
	InteractionContextDigest: "digest",
	InteractionContextAgent:  "agent",
}

var strToInteractionContext = reverseMap(interactionContextToStr)

var askChannelPolicyToStr = map[AskChannelPolicy]string{
	AskChannelFail: "fail",
	AskChannelWarn: "warn",
}

var strToAskChannelPolicy = reverseMap(askChannelPolicyToStr)

// jsonAnswerer is the wire shape of AnswererControls, embedded in the
// mirrors of agent, judge, human and workflow. The keys are the DSL property
// names; a property not written has no key, a written zero keeps its key.
type jsonAnswerer struct {
	InteractionContext    *string  `json:"interaction_context,omitempty"`
	InteractionMaxDepth   *int     `json:"interaction_max_depth,omitempty"`
	InteractionMaxCostUSD *float64 `json:"interaction_max_cost_usd,omitempty"`
	InteractionTimeout    *string  `json:"interaction_timeout,omitempty"`
	OnAskChannelMissing   *string  `json:"on_ask_channel_missing,omitempty"`
}

func answererToJSON(c AnswererControls) jsonAnswerer {
	j := jsonAnswerer{
		InteractionMaxDepth:   c.InteractionMaxDepth,
		InteractionMaxCostUSD: c.InteractionMaxCostUSD,
		InteractionTimeout:    c.InteractionTimeout,
	}
	if c.InteractionContext != nil {
		w := interactionContextToStr[*c.InteractionContext]
		j.InteractionContext = &w
	}
	if c.OnAskChannelMissing != nil {
		w := askChannelPolicyToStr[*c.OnAskChannelMissing]
		j.OnAskChannelMissing = &w
	}
	return j
}

// answererFromJSON refuses what the parser refuses: a word outside the
// property's list and a negative ceiling. The .bot has no signed number, so a
// negative one would not survive an unparse.
func answererFromJSON(j jsonAnswerer) (AnswererControls, error) {
	c := AnswererControls{InteractionTimeout: j.InteractionTimeout}
	if j.InteractionContext != nil {
		v, ok := strToInteractionContext[*j.InteractionContext]
		if !ok {
			return AnswererControls{}, fmt.Errorf("astjson: unknown interaction_context %q (none, digest, agent)", *j.InteractionContext)
		}
		c.InteractionContext = &v
	}
	if j.OnAskChannelMissing != nil {
		v, ok := strToAskChannelPolicy[*j.OnAskChannelMissing]
		if !ok {
			return AnswererControls{}, fmt.Errorf("astjson: unknown on_ask_channel_missing %q (fail, warn)", *j.OnAskChannelMissing)
		}
		c.OnAskChannelMissing = &v
	}
	if d := j.InteractionMaxDepth; d != nil {
		if *d < 0 {
			return AnswererControls{}, fmt.Errorf("astjson: interaction_max_depth must be a non-negative integer, got %d", *d)
		}
		c.InteractionMaxDepth = d
	}
	if usd := j.InteractionMaxCostUSD; usd != nil {
		if *usd < 0 {
			return AnswererControls{}, fmt.Errorf("astjson: interaction_max_cost_usd must be a non-negative number, got %g", *usd)
		}
		c.InteractionMaxCostUSD = usd
	}
	return c, nil
}
