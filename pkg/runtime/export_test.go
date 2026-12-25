package runtime

// WithHumanInstructionsObserver reports each rendering of a human node's
// instructions.
func WithHumanInstructionsObserver(observe func()) EngineOption {
	return func(e *Engine) { e.onHumanInstructions = observe }
}
