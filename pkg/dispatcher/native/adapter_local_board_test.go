package native

import "testing"

// The dispatcher writes a run's outcome only to a board it can reach on disk:
// the adapter hands out its file store, and nothing for any other backend.
func TestAdapterLocalBoardIsTheFileStoreOnly(t *testing.T) {
	st, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if got := NewAdapter(st).LocalBoard(); got != BoardStore(st) {
		t.Fatalf("LocalBoard() = %v; want the file store", got)
	}
	// A BoardStore that is not the file store (the Mongo one in the cloud) is
	// wrapped in a type of its own.
	if got := NewAdapter(struct{ BoardStore }{st}).LocalBoard(); got != nil {
		t.Fatalf("LocalBoard() of a foreign backend = %v; want nil", got)
	}
}
