package cli

import (
	"context"
	"io"
	"testing"

	"github.com/arketov/iterion/internal/subbottest"
	"github.com/arketov/iterion/pkg/runview"
	"github.com/arketov/iterion/pkg/store"
)

func TestCLISubbotBundleResourceScope(t *testing.T) {
	for _, kind := range subbottest.BundleKinds() {
		t.Run(kind, func(t *testing.T) {
			f := subbottest.New(t, kind)
			t.Chdir(f.Workspace)
			t.Setenv("ITERION_SANDBOX_DEFAULT", "none")
			ctx := context.Background()
			if err := RunRun(ctx, RunOptions{File: f.Parent, StoreDir: f.Store, RunID: "parent"}, &Printer{W: io.Discard, Format: OutputJSON}); err != nil {
				t.Fatal(err)
			}
			st, err := store.New(f.Store)
			if err != nil {
				t.Fatal(err)
			}
			f.Assert(t, ctx, st, "parent", runview.CompileBundleWorkflow, runview.SubbotChildBotIdentity)
		})
	}
}
