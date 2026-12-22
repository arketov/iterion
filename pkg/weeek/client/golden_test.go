package client_test

import (
	"errors"
	"flag"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/arketov/iterion/pkg/weeek/client"
	"github.com/arketov/iterion/pkg/weeek/weeektest"
)

var updateGolden = flag.Bool("update-weeek-client-golden", false, "rewrite testdata/error_texts.golden after a deliberate change of a client error text")

const goldenPath = "testdata/error_texts.golden"

// Г5 (client part): the text of the error of every class of the client, as
// the operator sees it in the status. The golden file was written from the
// contract (client spec, "Классы ошибок": the class, the call, the status and
// a fixed template) before the code, and the output must match it byte for
// byte; a changed text is a changed contract, so the owner document changes in
// the same commit. No token value appears in the file.
func TestErrorTexts_MatchGoldenG5(t *testing.T) {
	var lines []string
	add := func(name string, err error) {
		t.Helper()
		var ce *client.Error
		if !errors.As(err, &ce) {
			t.Fatalf("%s: %v is not a client Error", name, err)
		}
		lines = append(lines, name+"\t"+string(ce.Class)+"\t"+ce.Error())
	}
	projects := func(c *client.Client) error { _, err := c.Projects(ctx); return err }
	boards := func(c *client.Client) error { _, err := c.Boards(ctx, pid); return err }
	injected := func(path string, act weeektest.Action, call func(*client.Client) error) error {
		f := newFixture(t, 1)
		f.w.AddRule(weeektest.Rule{Path: path, Nth: 1, Action: act})
		return call(f.client())
	}

	add("token_rejected", injected("/tm/projects", weeektest.Respond(401, ""), projects))
	add("forbidden", injected("/tm/projects", weeektest.Respond(403, ""), projects))
	add("unavailable_5xx", injected("/tm/projects", weeektest.Respond(503, ""), projects))
	add("unavailable_cut", injected("/tm/projects", weeektest.Abort(-1), projects))
	add("rate_limited", injected("/tm/projects", weeektest.Respond(429, ""), projects))
	add("not_found", injected("/tm/boards", weeektest.Respond(404, ""), boards))
	add("request_rejected", injected("/tm/projects", weeektest.Respond(422, ""), projects))
	add("weeek_refused", injected("/tm/projects", weeektest.Respond(200, `{"success":false}`), projects))
	add("contract_redirect", injected("/tm/projects", weeektest.Respond(302, "", "Location", "/x"), projects))
	add("contract_body", injected("/tm/projects", weeektest.Respond(200, "not json"), projects))

	{
		f := newFixture(t, 1)
		f.w.AddRule(weeektest.Rule{Path: "/tm/tasks/{id}/complete", Nth: 1, Action: weeektest.NoChange()})
		cl := f.client()
		if err := cl.Complete(ctx, 1); err != nil {
			t.Fatal(err)
		}
		_, err := cl.Confirm(ctx, 1, bid, client.Expect{Completed: boolp(true)})
		add("write_unconfirmed_read", err)
	}
	{
		f := newFixture(t, 1)
		add("write_unconfirmed_422", f.client().MoveToColumn(ctx, 1, colX))
	}
	{
		f := newFixture(t, 1)
		bad := client.New(f.tm, client.Options{Env: func(k string) string {
			if k == client.EnvAPIURL {
				return "ftp://example.org"
			}
			return ""
		}})
		t.Cleanup(bad.Close)
		add("misconfigured_base_url", projects(bad))
	}
	{
		f := newFixture(t, 1)
		add("misconfigured_timeout", projects(f.clientWith(f.tm, map[string]string{client.EnvRequestTimeout: "0"})))
	}
	{
		f := newFixture(t, 1)
		other := weeektest.NewTokenManager(t, f.tok, "api.weeek.net")
		add("misconfigured_lock", projects(f.clientWith(other, nil)))
	}
	{
		f := newFixture(t, 1)
		_, err := f.clientWith(nil, nil).CheckToken(ctx, "has space")
		add("misconfigured_token_form", err)
	}
	{
		f := newFixture(t, 1)
		add("misconfigured_no_token_source", projects(f.clientWith(nil, nil)))
	}
	{
		// The guard of the default address: the strict transport aimed at a
		// non-public literal, refused before a packet leaves.
		f := newFixture(t, 1)
		tm := weeektest.NewTokenManager(t, f.tok, "100.64.0.1")
		cl := client.New(tm, client.Options{Env: func(string) string { return "" }})
		t.Cleanup(cl.Close)
		u, _ := url.Parse("https://100.64.0.1:9/public/v1")
		cl.SetBaseURLForTest(u)
		add("misconfigured_not_public_host", projects(cl))
	}

	{
		// The gate of the comment read, closed by two events: the call it
		// refuses is the error of the capability.
		f := commentsFixture(t)
		f.w.SetContract(client.CapCommentsRead, weeektest.CommentsReadNoEndpoint)
		cl := f.client()
		_, event := cl.Comments(ctx, 1)
		_, _ = cl.Comments(ctx, 1)
		_, closed := cl.Comments(ctx, 1)
		add("contract_unconfirmed_gate", closed)
		add("comments_not_found", event)
	}
	{
		f := newFixture(t, 1)
		f.w.AddTag(weeektest.TagSpec{ID: 1, Title: "a"})
		f.w.SetContract(client.CapTagsWrite, weeektest.TagsWriteSideEffect)
		cl := f.client()
		task, _ := f.w.Task(1)
		if err := cl.SetTags(ctx, 1, []int64{1}); err != nil {
			t.Fatal(err)
		}
		_, err := cl.Confirm(ctx, 1, bid, client.Expect{TagsSet: true, Tags: []int64{1},
			Guard: &client.Guard{Title: task.Title, Description: task.Description, Column: colTodo}})
		add("contract_unconfirmed_side_write", err)
	}
	{
		f := commentsFixture(t)
		f.w.SetContract(client.CapCommentsWrite, weeektest.CommentsWriteNoEndpoint)
		_, err := f.client().CreateComment(ctx, 1, "x")
		add("comment_write_refused", err)
	}
	{
		f := newFixture(t, 1)
		f.w.SetContract(client.CapTagsWrite, weeektest.TagsWriteNoChange)
		cl := f.client()
		if err := cl.SetTags(ctx, 1, []int64{1}); err != nil {
			t.Fatal(err)
		}
		_, err := cl.Confirm(ctx, 1, bid, client.Expect{TagsSet: true, Tags: []int64{1}})
		add("tags_write_unconfirmed", err)
	}
	{
		f := newFixture(t, 1)
		add("misconfigured_read_concurrency", projects(f.clientWith(f.tm, map[string]string{client.EnvReadConcurrency: "0"})))
	}

	got := strings.Join(lines, "\n") + "\n"
	if *updateGolden {
		if err := os.WriteFile(goldenPath, []byte(got), 0o644); err != nil {
			t.Fatalf("write golden: %v", err)
		}
		return
	}
	raw, err := os.ReadFile(filepath.FromSlash(goldenPath))
	if err != nil {
		t.Fatalf("read the golden (-update-weeek-client-golden writes it): %v", err)
	}
	want := strings.ReplaceAll(string(raw), "\r\n", "\n")
	if got != want {
		t.Fatalf("the error texts differ from %s (-update-weeek-client-golden rewrites it after a deliberate change):\n--- got:\n%s--- want:\n%s", goldenPath, got, want)
	}
}

func TestErrorTexts_GoldenCarriesNoTokenValue(t *testing.T) {
	raw, err := os.ReadFile(filepath.FromSlash(goldenPath))
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		if weeektest.ContainsToken(string(raw), weeektest.RandomToken(t)) {
			t.Fatal("the golden file carries a token value")
		}
	}
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if strings.Contains(line, "Bearer") || strings.Contains(line, "Authorization") {
			t.Fatalf("the golden line carries a header: %s", line)
		}
	}
}
