package native_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/arketov/iterion/pkg/dispatcher/native"
)

// The episode key is set by the auto-comment step alone: a client body that
// carries `episode` is dropped without an error, so no REST comment can forge
// a key (and so claim an episode's slot before iterion writes it).
func TestHTTPAddCommentDropsEpisodeFromTheBody(t *testing.T) {
	srv, s := newServerWithStore(t)
	defer srv.Close()
	iss, err := s.Create(native.Issue{Title: "forge attempt", State: "inbox"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	body := bytes.NewBufferString(`{"body":"forged","author":"operator","episode":"run:r1:end:1"}`)
	r, err := http.Post(srv.URL+"/issues/"+iss.ID+"/comments", "application/json", body)
	if err != nil {
		t.Fatalf("POST comment: %v", err)
	}
	defer r.Body.Close()
	if r.StatusCode != http.StatusOK {
		t.Fatalf("status %d; want 200 — an unknown body field is not an error", r.StatusCode)
	}
	var updated native.Issue
	if err := json.NewDecoder(r.Body).Decode(&updated); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(updated.Comments) != 1 || updated.Comments[0].Body != "forged" {
		t.Fatalf("comments = %+v; want the one comment", updated.Comments)
	}
	if updated.Comments[0].Episode != "" {
		t.Errorf("episode = %q on a REST comment; want it dropped", updated.Comments[0].Episode)
	}
	stored, err := s.Get(iss.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if stored.Comments[0].Episode != "" {
		t.Errorf("stored episode = %q; want empty", stored.Comments[0].Episode)
	}
	// The slot is still free for the real auto-comment.
	if added, err := s.AddEpisodeComment(iss.ID, "iterion", "Run [r1](/runs/r1) finished.", "run:r1:end:1"); err != nil || !added {
		t.Errorf("AddEpisodeComment after the forged body = (%v, %v); want (true, nil)", added, err)
	}
}
