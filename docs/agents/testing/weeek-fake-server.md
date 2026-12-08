# The fake WEEEK server (`pkg/weeek/weeektest`)

The tests of the WEEEK sync integration never talk to WEEEK. They talk to
`pkg/weeek/weeektest`: one **World** (the projects, boards, columns, tasks,
members, tags and comments a test sets, the tokens the fake accepts, a journal of
every request, the rules that inject failures, the contract switches) with two
views over it:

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

The specification of the v2 fake — state, routes, journal, injection, delay, the
data sets and the scenarios of the failures — is
[testing.md](../../features/weeek-sync-v2/spec/testing.md), "Поддельный сервер
WEEEK v2" and "Сценарии отказов как данные"; this page is how to use it.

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

- **The world of v2.** A project has several boards; a task has several
  placements (board, column) and carries assignees (a list, `null` or no key),
  tag ids and, on the comment routes, an ordered list of comments (id, author id,
  text, time that may be past, future, unparseable or absent, optional parent).
  The workspace has members (string ids that may repeat, in another letter case
  too), the owner of the token (an id that may match no member) and tags (titles
  may repeat). Two columns of one board may
  share a name. The operator actions of the world move any of it between passes:
  add a board, rename a column, move a task to another board, assign, tag, add a
  comment as a member, edit or delete one.
- **Routes 9–14.** `/ws/members`, `/user/me`, `/ws/tags`, `PUT /tm/tasks/{id}`
  (the body `{"tags": [...]}` replaces the set; other keys of the body are noted
  in the journal), `GET` and `POST /tm/tasks/{id}/comments` (the author of a
  created comment is the owner of the token of the request). Their defaults follow
  the API reference and the assumed comment contract, not a live observation, and
  the fake's own test says so.
- **Contract switches.** One per capability — reading comments, creating a
  comment, writing the tag set — "right" by default; each wrong variant (no
  endpoint, 422 on any text, a 2xx without a recognizable comment, written but not
  shown on read, text returned in another form, `hasMore` true, a write that
  erases the title, a 2xx that leaves the set unchanged, 405) is data the test
  sets and changes between passes.
- **Injection.** `w.AddRule(Rule{Method, Path, Query, Nth, Times, Action, Delay,
  Before, After})`: a pattern (`/tm/tasks/{id}`, `offset=100`, and in v2 the label
  of the token as well, so one binding fails while its neighbour passes), the ordinal of the
  matching request (0 = every one), and an `Action` — `Respond` (status, headers
  such as `Retry-After` in seconds, as an HTTP date, zero, negative or rubbish, raw
  body), `Abort` (close before the headers or after n body bytes; the state is
  applied, so it is a lost answer), `Hang`, `NoChange` (success without change),
  `ReplaceRead` (what the confirming read returns). Rules are checked in the
  order added; every matching rule counts the request, the first firing rule with
  an `Action` decides the answer.
- **Between requests.** `Before` / `After` hooks run synchronously in the order
  of the requests and may call any method of the World (an operator action,
  `AcceptToken`, …): "between two pages", "between the write and the confirming
  read", "token replaced between requests", "stop the pass after request n".
- **Delay.** A fixed delay per request and a delay per rule, in two modes: real
  (the server waits; only the load test of НФТ-6 uses it) and virtual (the server
  advances the controlled clock the worker and the pass share, without waiting;
  the tests of the term, the lease and the cursor use it).
- **Journal.** `w.Log()` — sequence number, method, path, query, body (with a
  mark when a tag write carries a key other than `tags`), board and task id, token
  *label* (`old`, `new`, `foreign`, `none`; never the value), kind (the five
  counters of the client — structure, one task, comments, screen, write — and
  "unknown route"), decision, status, for a write whether it was applied, the
  moment by the server's clock, the number of requests in flight by the same token
  and the marks the test puts before and after a pass. `w.Counts()` is compared
  with `client.Counters()`; `w.MaxConcurrent()` proves "at most N requests in
  flight"; `w.UnknownRoutes()` must be empty at the end of every pass-layer test
  (guard О10) — a client that writes anything but the five writes, or creates a
  tag, shows there.
- **Defaults follow the live observations** the client contract stands on: a task
  list without `perPage` serves 20, `boards` / `board-columns` / `tasks` without
  their id parameter are 422, a move into a column of another board is 422,
  `complete` / `un-complete` are idempotent, an unknown route is 404 and marked.

The fake's own tests (`server_test.go`) pin those defaults and the behaviour of
each switch variant; change a default only together with the client contract.
