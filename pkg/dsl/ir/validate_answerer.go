package ir

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// validateAnswererTimeouts is C122 for `interaction_timeout:`, on every node
// that writes one and on the workflow: a Go duration of zero or more. Unlike
// a node's `timeout:` no ${…} is expanded — a run reads no environment
// (ADR-132) — and zero is valid: it lifts the ceiling.
func (c *compiler) validateAnswererTimeouts(w *Workflow) {
	check := func(scope, id, kind string, v *string) {
		if v == nil {
			return
		}
		d, err := time.ParseDuration(*v)
		reason := ""
		switch {
		case err != nil:
			reason = err.Error()
		case d < 0:
			reason = "the duration must be zero or positive"
		default:
			return
		}
		c.errorfAtProperty(DiagInvalidNodeTimeout, scope, id, "interaction_timeout",
			"%s %q has an invalid interaction_timeout %q: %s", kind, id, *v, reason)
	}
	for id, node := range w.Nodes {
		check("node", id, node.NodeKind().String(), nodeAnswererControls(node).InteractionTimeout)
	}
	check("workflow", w.Name, "workflow", w.Answerer.InteractionTimeout)
}

// validateAskUserMentions is C362: an agent or judge whose own prompt text
// names ask_user while its effective interaction is none. No ask_user tool is
// registered for such a node, so the instruction cannot be followed. A human
// node never has an effective none.
func (c *compiler) validateAskUserMentions(w *Workflow) {
	for id, node := range w.Nodes {
		n, ok := node.(LLMNode)
		if !ok || n.GetInteractionFields().Interaction != InteractionNone {
			continue
		}
		f := n.GetLLMFields()
		var named []string
		for _, text := range []struct{ prop, prompt string }{{"system", f.SystemPrompt}, {"user", f.UserPrompt}} {
			if p := w.Prompts[text.prompt]; p != nil && mentionsAskUser(p.Body) {
				named = append(named, text.prop)
			}
		}
		if len(named) == 0 {
			continue
		}
		where := named[0] + " prompt"
		if len(named) > 1 {
			where = strings.Join(named, " and ") + " prompts"
		}
		c.warnfAtProperty(DiagAskUserWithoutInteraction, "node", id, named[0],
			"%s %q names ask_user in its %s, but its interaction is none — no ask_user tool is registered for it, so the instruction cannot be followed: set interaction (llm, llm_or_human or human) on the node or the workflow, or remove the mention",
			node.NodeKind(), id, where)
	}
}

// mentionsAskUser reports whether a prompt body names ask_user outside its
// {{…}} expressions: a reference to a node called ask_user_helper is not an
// instruction to call the tool. Each literal stretch is searched on its own,
// so removing an expression cannot splice a mention together.
func mentionsAskUser(body string) bool {
	const tool = "ask_user"
	for {
		start := strings.Index(body, "{{")
		if start < 0 {
			break
		}
		end := strings.Index(body[start:], "}}")
		if end < 0 {
			break
		}
		if strings.Contains(body[:start], tool) {
			return true
		}
		body = body[start+end+2:]
	}
	return strings.Contains(body, tool)
}

// answererProp is one of the answerer's controls a declaration wrote, with
// its value as a diagnostic spells it.
type answererProp struct{ name, value string }

// writtenAnswererProps lists what c wrote, in the properties' fixed order.
func writtenAnswererProps(c AnswererControls) []answererProp {
	var out []answererProp
	add := func(name, value string) { out = append(out, answererProp{name, value}) }
	if c.InteractionContext != nil {
		add("interaction_context", c.InteractionContext.String())
	}
	if c.InteractionMaxDepth != nil {
		add("interaction_max_depth", strconv.Itoa(*c.InteractionMaxDepth))
	}
	if c.InteractionMaxCostUSD != nil {
		add("interaction_max_cost_usd", strconv.FormatFloat(*c.InteractionMaxCostUSD, 'f', -1, 64))
	}
	if c.InteractionTimeout != nil {
		add("interaction_timeout", strconv.Quote(*c.InteractionTimeout))
	}
	if c.OnAskChannelMissing != nil {
		add("on_ask_channel_missing", c.OnAskChannelMissing.String())
	}
	return out
}

// answererUnread says why a node does not read one of the controls; the
// reasons are in the order a diagnostic prefers them.
type answererUnread int

const (
	answererRead          answererUnread = iota // the node reads it
	answererUnreadMode                          // no answerer runs in this mode
	answererUnreadHuman                         // a human node has no chain and no ask_user channel
	answererUnreadContext                       // a ceiling of one answer at interaction_context: agent only
)

// answererReadBy reports whether node n reads the control prop, given its
// effective mode and context.
func (w *Workflow) answererReadBy(n Node, prop string) answererUnread {
	if mode := NodeInteraction(n); mode != InteractionLLM && mode != InteractionLLMOrHuman {
		return answererUnreadMode
	}
	switch prop {
	case "interaction_max_depth", "on_ask_channel_missing":
		if n.NodeKind() == NodeHuman {
			return answererUnreadHuman
		}
	case "interaction_max_cost_usd", "interaction_timeout":
		if w.AnswererSettings(n).Context != InteractionContextAgent {
			return answererUnreadContext
		}
	}
	return answererRead
}

// validateAnswererControlsRead is C363: a control of the answerer written
// where nothing reads it. A node's own value is judged against that node; a
// workflow value against every node that would inherit it, so a value one
// node reads draws nothing, on the workflow or on a node it does not reach.
func (c *compiler) validateAnswererControlsRead(w *Workflow) {
	var answerable []Node
	for id, node := range w.Nodes {
		switch node.(type) {
		case LLMNode, *HumanNode:
		default:
			continue
		}
		answerable = append(answerable, node)
		for _, p := range writtenAnswererProps(nodeAnswererControls(node)) {
			why := w.answererReadBy(node, p.name)
			if why == answererRead {
				continue
			}
			c.warnfAtProperty(DiagAnswererControlUnread, "node", id, p.name,
				"%s %q declares %s: %s, but %s", node.NodeKind(), id, p.name, p.value, w.answererUnreadNode(node, p.name, why))
		}
	}
	for _, p := range writtenAnswererProps(w.Answerer) {
		reads := func(n Node) bool { return w.answererReadBy(n, p.name) == answererRead }
		inherits := func(n Node) bool {
			return reads(n) && !slices.ContainsFunc(writtenAnswererProps(nodeAnswererControls(n)),
				func(own answererProp) bool { return own.name == p.name })
		}
		if slices.ContainsFunc(answerable, inherits) {
			continue
		}
		why := "every node that would read it declares its own value: remove it"
		if !slices.ContainsFunc(answerable, reads) {
			why = w.answererUnreadRun(answerable, p.name)
		}
		c.warnfAtProperty(DiagAnswererControlUnread, "workflow", w.Name, p.name,
			"workflow %q declares %s: %s, but no node reads it — %s", w.Name, p.name, p.value, why)
	}
}

// answererUnreadNode completes a node's C363: the reason, and the remedy.
func (w *Workflow) answererUnreadNode(n Node, prop string, why answererUnread) string {
	switch why {
	case answererUnreadMode:
		return fmt.Sprintf("its interaction is %s — only llm and llm_or_human run an answerer: remove it, or set the interaction that reads it", NodeInteraction(n))
	case answererUnreadHuman:
		if prop == "interaction_max_depth" {
			return "a human node answers once and has no chain of auto-answers — nothing reads it: remove it"
		}
		return "a human node has no ask_user channel — nothing reads it: remove it"
	default:
		return fmt.Sprintf("its interaction_context is %s — the answerer makes one call and the ceiling applies at agent only: remove it, or set interaction_context: agent", w.AnswererSettings(n).Context)
	}
}

// answererUnreadRun completes the workflow's C363 when no node of the run
// reads the control, whatever it declares itself.
func (w *Workflow) answererUnreadRun(nodes []Node, prop string) string {
	// The furthest any node gets through the conditions: a run with one
	// answerer is not told that none runs.
	furthest := answererUnreadMode
	for _, n := range nodes {
		furthest = max(furthest, w.answererReadBy(n, prop))
	}
	switch furthest {
	case answererUnreadHuman:
		return "only human nodes run an answerer here, and they have no chain of auto-answers and no ask_user channel: remove it"
	case answererUnreadContext:
		return "no answerer runs at interaction_context: agent, where the ceiling applies: remove it, or set interaction_context: agent"
	default:
		return "no node's interaction is llm or llm_or_human: remove it, or set the interaction that reads it"
	}
}
