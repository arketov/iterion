package native_test

import (
	"context"
	"testing"

	"github.com/arketov/iterion/pkg/dispatcher/native"
)

func TestPromoteUnblockedDependentsToBacklog(t *testing.T) {
	s, err := native.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	mesh, err := s.Create(native.Issue{Title: "mesh", State: native.StateInProgress, Bot: "mesh"})
	if err != nil {
		t.Fatal(err)
	}
	feature, err := s.Create(native.Issue{
		Title:    "feature",
		State:    native.StateWaitingDeps,
		Bot:      "feature",
		Blockers: []string{mesh.ID},
	})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := s.SetState(mesh.ID, native.StateDone); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(feature.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != native.StateBacklog {
		t.Fatalf("feature state = %q, want backlog after unblock", got.State)
	}

	// Audit: issue_unblocked event present.
	found := false
	_ = s.ScanEvents(func(ev *native.Event) bool {
		if ev.Type == native.EvtIssueUnblocked && ev.IssueID == feature.ID {
			found = true
			return false
		}
		return true
	})
	if !found {
		t.Fatal("expected issue_unblocked event")
	}
}

func TestPromoteUnblockedDependentsAutoReady(t *testing.T) {
	s, err := native.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	mesh, _ := s.Create(native.Issue{Title: "mesh", State: native.StateInProgress, Bot: "mesh"})
	feature, _ := s.Create(native.Issue{
		Title:    "feature",
		State:    native.StateWaitingDeps,
		Bot:      "feature",
		Blockers: []string{mesh.ID},
		BotArgs:  map[string]string{"auto_ready": "true"},
	})
	if _, err := s.SetState(mesh.ID, native.StateDone); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Get(feature.ID)
	if got.State != native.StateReady {
		t.Fatalf("auto_ready feature state = %q, want ready", got.State)
	}
	if !native.CanLaunch(s, got) {
		t.Fatal("auto_ready feature must be CanLaunch after unblock")
	}
}

func TestCreateRejectsBlockerCycle(t *testing.T) {
	s, err := native.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	a, _ := s.Create(native.Issue{Title: "a", State: native.StateBacklog})
	b, err := s.Create(native.Issue{Title: "b", State: native.StateBacklog, Blockers: []string{a.ID}})
	if err != nil {
		t.Fatal(err)
	}
	// Patch a to block on b → cycle.
	blockers := []string{b.ID}
	if _, err := s.Update(a.ID, native.Patch{Blockers: &blockers}); err == nil {
		t.Fatal("expected cycle rejection on Update")
	}
}

func TestWaitingDepsNotDispatched(t *testing.T) {
	a, s := newAdapter(t)
	_, _ = s.Create(native.Issue{
		Title: "waiting",
		State: native.StateWaitingDeps,
		Bot:   "feature",
	})
	// Also put a ready free ticket so the board isn't empty of eligibles.
	ready, _ := s.Create(native.Issue{Title: "go", State: native.StateReady, Bot: "mesh"})
	cands, err := a.ListCandidates(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range cands {
		if c.ID != ready.ID {
			t.Fatalf("unexpected candidate %s", c.ID)
		}
	}
	if len(cands) != 1 {
		t.Fatalf("candidates = %d, want 1", len(cands))
	}
}

func hasUnblockedEvent(t *testing.T, s *native.Store, id string) bool {
	t.Helper()
	found := false
	_ = s.ScanEvents(func(ev *native.Event) bool {
		if ev.Type == native.EvtIssueUnblocked && ev.IssueID == id {
			found = true
			return false
		}
		return true
	})
	return found
}

func TestSetStateWaitingDepsReleasesWhenBlockersAlreadyDone(t *testing.T) {
	s, err := native.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	done, _ := s.Create(native.Issue{Title: "closed", State: native.StateDone})
	open, _ := s.Create(native.Issue{Title: "open", State: native.StateInProgress})
	free, err := s.Create(native.Issue{Title: "free", State: native.StateBacklog, Bot: "feature", Blockers: []string{done.ID}})
	if err != nil {
		t.Fatal(err)
	}
	held, err := s.Create(native.Issue{Title: "held", State: native.StateBacklog, Bot: "feature", Blockers: []string{done.ID, open.ID}})
	if err != nil {
		t.Fatal(err)
	}

	got, err := s.SetState(free.ID, native.StateWaitingDeps)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != native.StateBacklog {
		t.Fatalf("returned state = %q, want backlog (blockers already done)", got.State)
	}
	if stored, _ := s.Get(free.ID); stored.State != native.StateBacklog {
		t.Fatalf("stored state = %q, want backlog (blockers already done)", stored.State)
	}
	if !hasUnblockedEvent(t, s, free.ID) {
		t.Fatal("expected issue_unblocked event")
	}

	if _, err := s.SetState(held.ID, native.StateWaitingDeps); err != nil {
		t.Fatal(err)
	}
	if stored, _ := s.Get(held.ID); stored.State != native.StateWaitingDeps {
		t.Fatalf("card with an open blocker state = %q, want waiting_deps", stored.State)
	}
}

func TestUpdateBlockersReleasesWaitingDepsWhenAllDone(t *testing.T) {
	s, err := native.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	open, _ := s.Create(native.Issue{Title: "open", State: native.StateInProgress})
	done, _ := s.Create(native.Issue{Title: "closed", State: native.StateDone})
	card, err := s.Create(native.Issue{
		Title: "card", State: native.StateWaitingDeps, Bot: "feature",
		Blockers: []string{open.ID}, BotArgs: map[string]string{"auto_ready": "true"},
	})
	if err != nil {
		t.Fatal(err)
	}

	still := []string{open.ID, done.ID}
	if _, err := s.Update(card.ID, native.Patch{Blockers: &still}); err != nil {
		t.Fatal(err)
	}
	if stored, _ := s.Get(card.ID); stored.State != native.StateWaitingDeps {
		t.Fatalf("state = %q with an open blocker, want waiting_deps", stored.State)
	}

	closed := []string{done.ID}
	if _, err := s.Update(card.ID, native.Patch{Blockers: &closed}); err != nil {
		t.Fatal(err)
	}
	if stored, _ := s.Get(card.ID); stored.State != native.StateReady {
		t.Fatalf("state = %q after blockers replaced by a done one, want ready (auto_ready)", stored.State)
	}
}

func TestDispatcherPollReleasesWaitingDepsWithClosedBlockers(t *testing.T) {
	a, s := newAdapter(t)
	done, _ := s.Create(native.Issue{Title: "closed", State: native.StateDone})
	open, _ := s.Create(native.Issue{Title: "open", State: native.StateInProgress})
	// Created straight into waiting_deps: no transition ever announces it.
	stuck, err := s.Create(native.Issue{
		Title: "stuck", State: native.StateWaitingDeps, Bot: "feature",
		Blockers: []string{done.ID}, BotArgs: map[string]string{"auto_ready": "true"},
	})
	if err != nil {
		t.Fatal(err)
	}
	waits, err := s.Create(native.Issue{
		Title: "waits", State: native.StateWaitingDeps, Bot: "feature",
		Blockers: []string{done.ID, open.ID}, BotArgs: map[string]string{"auto_ready": "true"},
	})
	if err != nil {
		t.Fatal(err)
	}

	cands, err := a.ListCandidates(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	gotStuck := false
	for _, c := range cands {
		switch c.ID {
		case stuck.ID:
			gotStuck = true
		case waits.ID:
			t.Fatalf("card %s with an open blocker must not be a candidate", waits.ID)
		}
	}
	if !gotStuck {
		t.Fatalf("candidates = %+v, want the released card %s", cands, stuck.ID)
	}
	if stored, _ := s.Get(waits.ID); stored.State != native.StateWaitingDeps {
		t.Fatalf("card with an open blocker state = %q, want waiting_deps", stored.State)
	}
	if !hasUnblockedEvent(t, s, stuck.ID) {
		t.Fatal("expected issue_unblocked event")
	}
}
