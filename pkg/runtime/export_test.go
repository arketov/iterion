package runtime

// WithAnswererOffered stands in for the capability registry's
// interaction-answerer-agent cells: offered says which backends serve the
// answerer at interaction_context agent.
func WithAnswererOffered(offered func(backend string) bool) EngineOption {
	return func(e *Engine) { e.answererOffered = offered }
}

// WithHumanInstructionsObserver reports each rendering of a human node's
// instructions.
func WithHumanInstructionsObserver(observe func()) EngineOption {
	return func(e *Engine) { e.onHumanInstructions = observe }
}
