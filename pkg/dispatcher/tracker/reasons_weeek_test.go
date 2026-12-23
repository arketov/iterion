package tracker

import "testing"

// The two WEEEK reasons are descriptive: a move carrying them fires triggers
// like a person's and the card does not read as "moved by a machine". The
// machine set is an explicit enumeration and must not have grown.
func TestWeeekReasonsAreDescriptiveNotMachine(t *testing.T) {
	if ReasonWeeekCompleted != "weeek_completed" || ReasonWeeekMoved != "weeek_moved" {
		t.Fatalf("reason values are a stored contract: got %q and %q", ReasonWeeekCompleted, ReasonWeeekMoved)
	}
	for _, r := range []string{ReasonWeeekCompleted, ReasonWeeekMoved, "weeek_completed", "weeek_moved"} {
		if IsMachineReason(r) {
			t.Errorf("%q must not be a machine reason", r)
		}
	}
}

func TestMachineReasonSetIsUnchanged(t *testing.T) {
	machine := []string{
		ReasonWatchdog, ReasonStateRename, ReasonStateDelete, ReasonFieldRename, ReasonFieldDelete,
		ReasonUnlaunchable, ReasonLaunchRefused,
	}
	descriptive := []string{
		ReasonUnblocked, ReasonRunFinished, ReasonRunFailed, ReasonLaunchGivenUp,
		ReasonWeeekCompleted, ReasonWeeekMoved, "",
	}
	for _, r := range machine {
		if !IsMachineReason(r) {
			t.Errorf("%q must stay a machine reason", r)
		}
	}
	for _, r := range descriptive {
		if IsMachineReason(r) {
			t.Errorf("%q must stay descriptive (not machine)", r)
		}
	}
}
