# Testing — the domain

| Leaf | Read it when |
|---|---|
| [testing.md](testing.md) | Studio authentication, test layers, capability census, leaks, process-stream captures and sweep roots. |
| [windows-host.md](windows-host.md) | A test is red on a Windows host: production defect or POSIX-bound test, the `[platform]` skip, backslash / mode-bit / PATHEXT / `pwd` / `USERPROFILE` traps. |
| [flakes.md](flakes.md), [corrected](flakes-corrected.md) | Machine-dependent failures, evidence and re-checks. Move fixes proved by mutation to the corrected page (ACP exit, K=3 retries, stream shutdown, allocator rounding). |
| [suite-scheduling.md](suite-scheduling.md) | Timeouts, Mongo, fixtures, Python reuse, wire limits, virtual time, scans and race shards. |
| [host-shaped-witnesses.md](host-shaped-witnesses.md) | Re-auditing the seven host-sensitive packages: signals, wall-clock bounds, the Kubernetes pod-mount witness. |
| [deployment-posture-bench.md](deployment-posture-bench.md) | Testing the shipped image's securityContext: Landlock results and seccomp mode versus profile. |
| [posture-bench-remote.md](posture-bench-remote.md) | The posture bench on a cluster this host does not own, runner or sandbox pod: the bench image built from the deployment's own digest, the kubectl driver, the runtime it attributes, the control it does not earn (`task bench:codemode-bench-image`, `bench:codemode-remote`). |
| [native-ceiling.md](native-ceiling.md) | The memory bound `RLIMIT_DATA` does not reach (a `MAP_SHARED`/memfd payload): the parent's resident-set probe, `oom_score_adj`, the overshoot it admits, and the in-pod leg still owed. |
| [posture-bench-mutants.md](posture-bench-mutants.md) | The posture bench's mutant register: what each one removes, what it made red, and the one assumed survivor. Adding a guard there means adding its mutant here. |
| [engine-contracts.md](engine-contracts.md) | A bot delegates to an external CLI (ultra11y for rgaa-audit): real pins, Inclusion diff/filename contracts, pin upgrades and regression tests. |
| [process-fixtures.md](process-fixtures.md) | CLI captures, sweep roots, chart scratch, PID publication, corpus copies, command-test HOME, installed binaries, recursive tests and host state. |
| [load-margins.md](load-margins.md) | A wall-clock bound blew on a loaded runner: re-pricing it by ratio or explicit margin, never a guessed constant. |
| [background-oracles.md](background-oracles.md) | Proving an immediate background-session end independently of CLI startup, and distinguishing it from budget assertions. |
| [boundary-oracles.md](boundary-oracles.md) | Redaction bounds, fmt deadlines, Mongo/watch, leases, parser work, React titles/menu, sign-out retries, pricing isolation. |
| [weeek-fake-server.md](weeek-fake-server.md) | Testing anything that talks to WEEEK: the fake HTTP server and its in-memory twin over one World (boards, assignees, tags, members, comments), the failure-injection rules, the contract switches, real and virtual delay, the request journal, parity of the two. |
| [weeek-replicas.md](weeek-replicas.md) | The WEEEK sync's layer Р: two or more replicas over one binding store (memory, file, Mongo) on real goroutines and a controlled clock, the journal-based "one pass per interval" claim, the guard tests О1/О3/О4/О5/О6, golden Г1 and the НФТ-6 load test (30 boards, 1000 linked tasks, 50 ms a request). |
| [weeek-rest.md](weeek-rest.md) | The WEEEK REST family R1–R12 (no R4): the rig over the real handlers and the fake WEEEK, goldens Г2 and Г3, guard О7, the real-server tests (`Origin`, rights, reference) and the CLI golden Г4. |
| [weeek-binding-store.md](weeek-binding-store.md) | The WEEEK binding store: one contract suite run on memory, file, two file instances and Mongo; real-goroutine concurrency checks; the extra file and Mongo checks. |
| [weeek-acceptance.md](weeek-acceptance.md) | The WEEEK sync's closing checks: guard О2 (the token is found nowhere, with its negative control), coexistence with the GitHub binding (ФТ-2.3 of the first version), the guards О9 (the v1 keys are gone) and О10 (the journal guard), and the matrix check that every acceptance row (77 of ФТ, 22 of НФТ) names an existing test. |
