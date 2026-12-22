# The fake WEEEK server (`pkg/weeek/weeektest`)

The tests of the WEEEK sync integration never talk to WEEEK. They talk to
`pkg/weeek/weeektest`: one **World** (the projects, boards, columns, tasks,
members, tags and comments a test sets, the tokens the fake accepts, a journal of
every request, the rules that inject failures, the contract switches) with two
views over it:

- **`Server`** — an HTTP server on the loopback, served under `/public/v1` like
  the real API. The real `pkg/weeek/client` runs against it, so request counts,
  headers, timeouts, cut connections and redirects are proved on the wire.
- **`Memory`** — an in-memory twin of the `client.ProjectAPI` operations over
  the same World, journal and rules, without a network. The
  reads of a project snapshot run through `client.ReadProject` and the contract
  gates are `client.Gates`, the very code of the client, so the order of the
  reads, the isolation of a board and the gate rules cannot drift. The tests of the pass use it when
  the rules of the pass are on trial and not the transport. It refuses (with a
  panic naming the reason) what only a wire can reproduce: a raw 2xx body
  dictated by a rule, an `Override` of a field, foreign tasks in a list.

`weeektest/parity_test.go` and `weeektest/parity_v2_test.go`
(the project snapshot, the calls 9–14, every contract variant) run one list of
scenarios over both and require the same results, the same errors with their
level and gate marks, the same counters by the five kinds and the same journal.
A new behaviour of the client that the twin must follow gets a scenario there;
a failure of a scenario is data of the world (a rule, a switch, a hook), never
code of the twin.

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
  created comment is the owner of the token of the request). The comment routes
  take and give the text as `markdown`, list it as `{comments, hasMore}` paged by
  `limit` (1–100, default 50) and `offset`, and send no `success` key. All these
  defaults follow the API reference, not a live observation, and the fake's own
  test says so.
- **Contract switches.** `w.SetContract(client.CapCommentsRead | CapCommentsWrite |
  CapTagsWrite, weeektest.<Variant>)`. One per capability — reading comments, creating a
  comment, writing the tag set — "right" by default; each wrong variant (no
  endpoint, 422 on any text, a 2xx without a recognizable comment, written but not
  shown on read, text returned wrapped in markdown, a list that always announces more
  and never moves on, a write that
  erases the title, a 2xx that leaves the set unchanged, 405) is data the test
  sets and changes between passes.
- **Injection.** `w.AddRule(Rule{Method, Path, Query, Nth, Times, Action, Delay,
  Before, After})`: a pattern (`/tm/tasks/{id}`, `offset=100`, and in v2 the label
  of the token as well, so one binding fails while its neighbour passes), the ordinal of the
  matching request (0 = every one), and an `Action` — `Respond` (status, headers
  such as `Retry-After` in seconds, as an HTTP date, zero, negative or rubbish, raw
  body), `Abort` (close before the headers or after n body bytes; the state is
  applied, so it is a lost answer), `Hang`, `NoChange` (success without change),
  `ReplaceRead` (what the confirming read returns). `w.FailBoard(id, action)` fails
  the columns and the task pages of one board by its identifier. Rules are checked
  in the order added; every matching rule counts the request, the first firing rule with
  an `Action` decides the answer.
- **Between requests.** `Before` / `After` hooks run synchronously in the order
  of the requests and may call any method of the World (an operator action,
  `AcceptToken`, …): "between two pages", "between the write and the confirming
  read", "token replaced between requests", "stop the pass after request n".
- **Delay.** A fixed delay per request and a delay per rule, in two modes: real
  (the server waits; the load tests of `pkg/weeek`, the client's timeout and
  parallelism tests and the fake's own tests use it) and virtual (the server
  advances the controlled clock the worker and the pass share, without waiting;
  the tests of the term, the lease and the cursor use it): `vc :=
  weeektest.NewVirtualClock(start); w.SetVirtualDelay(vc)` makes `vc.Now` the clock of
  the server, and every request moves it by the delay it would have waited.
- **Journal.** `w.Log()` — sequence number, method, path, query, body (with a
  mark when a tag write carries a key other than `tags`), board and task id, token
  *label* (`old`, `new`, `foreign`, `none`; never the value), kind (the five
  counters of the client — structure, one task, comments, screen, write — and
  "unknown route"), decision, status, for a write whether it was applied, the
  moment by the server's clock, the number of requests in flight by the same token
  and the marks the test puts before and after a pass (`w.Mark("a")`,
  `w.Window("a", "b")`, `weeektest.WindowCounts`: "per pass" is the difference
  between two marks). `w.Counts()` is compared
  with `client.Counters()`; `w.MaxConcurrent()` proves "at most N requests in
  flight"; `w.UnknownRoutes()` is what a client that writes anything but the
  five writes, or creates a tag, leaves there.
- **Guard О10 over the passes.** `weeektest.Watch(t, w, limit, tokens...)` fails
  the test at its end when the journal holds an unknown route, a tag write with a
  body key besides `tags`, more than `limit` requests of one token in flight
  (not counted in a journal with a cut or hung request) or a value of a token;
  `w.Violations` is the same list on demand, with its negative control in
  `server_v2_test.go`. In `pkg/weeek` the tests that run whole passes against
  the fake call it: the reconcile harness, the world of the worker's replicas,
  the local studio of the root package and the mixed-fleet check
  (`rollout_test.go`).
- **Defaults follow the live observations** the client contract stands on: a task
  list without `perPage` serves 20, `boards` / `board-columns` / `tasks` without
  their id parameter are 422, a move into a column of another board is 422,
  `complete` / `un-complete` are idempotent, an unknown route is 404 and marked.

The fake's own tests (`server_test.go`, `server_v2_test.go`) pin those defaults and
the behaviour of each switch variant; the defaults of the calls 9–14 are named
`TestServerReference_…`, because they repeat the API reference, not a live
observation. Change a default only together with the client contract.

## Guard О10 in the client tests

The fixture of `pkg/weeek/client` checks at the end of every test
`w.Violations`: no request to an unknown route (a creation of a tag among them),
no tag write with a body key other than `tags`, the token value nowhere in the
journal, and no more requests in flight than the limit of the test — one, or the
largest `ITERION_WEEEK_READ_CONCURRENCY` of its clients; the test of two clients
side by side states two. It also checks the counters of the clients equal to the
journal by the five kinds. A test that wants to be exempt is a violation visible
in the diff.
