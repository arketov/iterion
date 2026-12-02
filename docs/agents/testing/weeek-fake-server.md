# The fake WEEEK server (`pkg/weeek/weeektest`)

The tests of the WEEEK board-sync integration never talk to WEEEK. They talk to
`pkg/weeek/weeektest`: one **World** (the projects, boards, columns and tasks a
test sets, the tokens the fake accepts, a journal of every request, the rules
that inject failures) with two views over it:

- **`Server`** — an HTTP server on the loopback, served under `/public/v1` like
  the real API. The real `pkg/weeek/client` runs against it, so request counts,
  headers, timeouts, cut connections and redirects are proved on the wire.
- **`Memory`** — an in-memory twin of the `client.API` operations over the same
  World, journal and rules, without a network. The tests of the pass use it when
  the rules of the pass are on trial and not the transport. It refuses (with a
  panic naming the reason) what only a wire can reproduce: a raw 2xx body
  dictated by a rule, an `Override` of a field, foreign tasks in a list.

`weeektest/parity_test.go` runs one list of scenarios over both and requires
the same results, the same counters by kind and the same journal. A new
behaviour of the client that the twin must follow gets a scenario there.

## Writing a test

```go
w := weeektest.NewWorld()
tok := weeektest.RandomToken(t)            // synthetic, random, never in code
w.AcceptToken(tok, "old")
w.AddProject(weeektest.ProjectSpec{ID: 10, Name: "Project"})
w.AddBoard(weeektest.BoardSpec{ID: 20, ProjectID: 10, Name: "Board"})
w.AddColumn(weeektest.ColumnSpec{ID: 100, BoardID: 20, Name: "Todo"})
w.AddTask(weeektest.TaskSpec{ID: 1, Places: []weeektest.Place{{Board: 20, Column: 100}}})
srv := weeektest.NewServer(t, w)
tm := weeektest.NewTokenManager(t, tok, srv.Host()) // a real token.Manager, locked to the fake's host
cl := client.New(tm, client.Options{Env: func(k string) string { /* ITERION_WEEEK_API_URL → srv.URL() */ }})
```

The address reaches a client through `Options.Env` (no process state), or through
`srv.Setenv(t)` for a test that must prove the real variable — that one is not
parallel (`t.Setenv`).

- **Injection.** `w.AddRule(Rule{Method, Path, Query, Nth, Times, Action, Delay,
  Before, After})`: a pattern (`/tm/tasks/{id}`, `offset=100`), the ordinal of the
  matching request (0 = every one), and an `Action` — `Respond` (status, headers
  such as `Retry-After`, raw body), `Abort` (close before the headers or after n
  body bytes; the state is applied, so it is a lost answer), `Hang`, `NoChange`
  (success without change), `ReplaceRead` (what the confirming read returns).
  Rules are checked in the order added; every matching rule counts the request,
  the first firing rule with an `Action` decides the answer.
- **Between requests.** `Before` / `After` hooks run synchronously in the order
  of the requests and may call any method of the World (`OperatorMove`,
  `OperatorDelete`, `AcceptToken`, …): "between two pages", "between the write
  and the confirming read", "token replaced between requests".
- **Journal.** `w.Log()` — sequence number, method, path, query, body, token
  *label* (`old`, `new`, `foreign`, `none`; never the value), kind (the three
  counters of the client), decision, status, and the number of requests in
  flight by the same token. `w.Counts()` is compared with `client.Counters()`;
  `w.MaxConcurrent()` proves "at most one request in flight"; `w.UnknownRoutes()`
  must be empty — a client that writes anything but the three writes shows there.
- **Defaults follow the live observations** the client contract stands on: a task
  list without `perPage` serves 20, `boards` / `board-columns` / `tasks` without
  their id parameter are 422, a move into a column of another board is 422,
  `complete` / `un-complete` are idempotent, an unknown route is 404 and marked.

The fake's own tests (`server_test.go`) pin those defaults; change a default only
together with the client contract.
