package platformcfg

import (
	"context"
	"testing"
	"time"
)

// A replacing write moves the stamp even when the clock has not passed the one
// it replaces (two writes of one clock tick): a writer still holding the
// replaced record must lose. A stamp an hour ahead stands for that clock.
func TestMemoryStore_AReplacingWriteAlwaysMovesTheStamp(t *testing.T) {
	ctx := context.Background()
	ahead := time.Now().UTC().Add(time.Hour)
	for name, write := range map[string]func(*MemoryStore[RoutingPolicyRecord]) error{
		"Put": func(st *MemoryStore[RoutingPolicyRecord]) error {
			return st.Put(ctx, RoutingPolicyRecord{})
		},
		"PutIfUnchanged": func(st *MemoryStore[RoutingPolicyRecord]) error {
			wrote, err := st.PutIfUnchanged(ctx, RoutingPolicyRecord{}, ahead)
			if err == nil && !wrote {
				t.Fatal("the write on the current stamp was refused")
			}
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			st := &MemoryStore[RoutingPolicyRecord]{rec: &RoutingPolicyRecord{UpdatedAt: ahead}}
			if err := write(st); err != nil {
				t.Fatalf("write: %v", err)
			}
			got, err := st.Get(ctx)
			if err != nil || got == nil || !got.UpdatedAt.After(ahead) {
				t.Fatalf("record = %+v, %v; want a stamp after %v", got, err, ahead)
			}
			wrote, err := st.PutIfUnchanged(ctx, RoutingPolicyRecord{}, ahead)
			if err != nil || wrote {
				t.Fatalf("a write on the replaced stamp = %v, %v; want it refused", wrote, err)
			}
		})
	}
}
