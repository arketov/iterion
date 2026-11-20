# Iterion Desktop — QA Checklist

Walk this list before tagging a release.

## Smoke

- [ ] `task desktop:build` produces a runnable binary on the current OS.
- [ ] First launch (no pre-existing config) shows the Welcome wizard.
      **Critical regression check** — this exercises the whole Wails-IPC path:
      Welcome only renders when `isDesktop && firstRunPending`, both of which
      require the SPA to have access to `window.go.main.App.*`. If you see
      the regular editor home page on a clean config, bindings are gone and
      the AssetServer handler / runtime injection path is broken (the bug
      [ADR-002](adr/002-desktop-assetserver-proxy.md) was created to fix).
- [ ] Open the WebView's DevTools (View → Toggle DevTools in dev builds)
      and confirm `window.go.main.App` and `window.runtime` are both
      defined. If undefined, Wails is not injecting the runtime into the
      AssetServer handler's HTML response (regression of ADR-002).
- [ ] Second launch restores the previous project + window geometry.
- [ ] `Help → About` shows the correct version + commit SHA.

## Multi-project

- [ ] Add three projects via the Welcome flow + `+ Add project…` in the
      switcher. All appear in the recent list.
- [ ] Cmd+P opens the switcher, fuzzy match works on name and path.
- [ ] Switching projects reloads the SPA on the right working directory.
- [ ] **Post-onboarding sanity:** complete the Welcome flow on a clean
      config, then on the studio home page verify that
        * the file list at the left actually populates (no spinner stuck +
          no `ERR_CONNECTION_REFUSED`),
        * a workflow can be opened and the Run console connects its
          `/api/ws/runs/...` WebSocket without errors in DevTools.
      In default daemon mode this proves the GUI attached to or spawned the
      selected project's headless daemon and that the AssetServer handler's
      `/api/*` proxy points at its `serverURL`. With
      `ITERION_DESKTOP_ATTACH_DAEMON=0`, the same check covers the fallback
      in-process server's fresh ephemeral bind and proxy cache invalidation.
- [ ] Cmd+P switch between two projects, then on the new project verify
      the same two checks above. The window URL in DevTools should remain
      the AssetServer URL (`wails://wails/` on Mac/Linux, `http://wails.
      localhost/` on Windows) — the handler retargets invisibly to the
      selected project's loopback upstream. The DevTools "Network" tab
      should show `/api/*` requests resolving against the AssetServer
      origin (forwarded to that selected local server) and `/api/ws/...`
      requests dialing
      `ws://127.0.0.1:<selected_port>/api/ws/runs/...` directly. Current local
      desktop builds omit any token query parameter because
      `GetSessionToken` returns an empty string; only a future hosted-auth
      desktop flow should add one.
- [ ] Open editor tabs and a recent file in two projects, then reload the
      window (Ctrl/Cmd+R): each project comes back with its own tabs and its
      own Recent list.
- [ ] **Open from disk…** (File menu and the editor start page, local
      project). The dialog is the OS's own, so walk the list below on
      Windows, macOS and Linux, one host per pass (the platform rows of
      [desktop-qa-checklist.md](desktop-qa-checklist.md)); its fixture
      (projects A, B and C, the files, links and the finished run),
      outcomes (`✓`, `✗`, `not run` with the reason, `obs` for a step that
      only records a result) and the exact steps are under *Multi-project*
      there, and the
      [test plan of the feature](features/desktop-open-file-dialog/spec/test-plan.md)
      (in Russian) is the source. Quit the desktop first so the project
      daemons are started by the build under test. A failure is filed
      under *Bug filing* in the checklist.
  - [ ] Item and neighbours: File reads New, Open… (Ctrl+O), **Open from
        disk…** (no shortcut), Import copy from disk…, Open recent,
        Examples; the start page has Open…, **Open from disk…**, Import
        copy…; Ctrl+O still opens the searchable picker, not the dialog.
  - [ ] Dialog: opens in the project root; `Workflow files (*.bot)` only
        (macOS greys out other files and shows no filter label); one file
        can be selected; Cancel changes nothing.
  - [ ] A `.bot` inside the project (`Sub/Flow.bot`) opens bound to it:
        the tab and the Recent entry say `Sub/Flow.bot`, Save rewrites
        that file and opens no Save As; from File it replaces the current
        tab's document with no confirmation when nothing is unsaved.
  - [ ] A file already open (including the current tab's own) only
        activates its tab: no confirmation, unsaved edits stay, no new
        Recent entry; a file not open replaces the active tab's document
        only after the dialog has closed and *Discard unsaved changes?*
        was accepted (refusing leaves the document, Recent untouched).
  - [ ] A file outside the project (`Outside/Out.bot`) shows a warning
        that names it, says it is outside the project and not opened, and
        points to Import copy…; nothing opens, Recent is unchanged, no
        content is shown, on the start page too.
  - [ ] A name that is not `.bot`, typed by hand (`notes.txt`, `.env`,
        also outside the project): the "not a workflow file" warning, not
        "outside the project", nothing changes. Unreachable where the
        dialog's filter refuses the name (macOS): record `not run`.
  - [ ] Cancel, Esc and the dialog's close button change nothing, with an
        unsaved edit and on the start page.
  - [ ] Symbolic links (`not run` without the right to create them): a
        link to a file outside the project is refused as outside; a file
        reached through a link to a folder inside the project is named by
        its real path (`Sub/Flow.bot`, not `Dir/Flow.bot`).
  - [ ] Two local projects: the dialog opens in the root of the pane's
        own project; the other project's file is refused as outside, and
        nothing opens in the other pane. Observation: a project nested
        in the first one (`Sub/ProjC`) — a file of it opens in the outer
        pane as `Sub/ProjC/c.bot`; record it (ОВ-2.5).
  - [ ] Cloud connection and browser studio (once, any platform): no
        **Open from disk…** in File or on the start page; Open…, Ctrl+O,
        Import copy… and Open recent work as before.
  - [ ] Windows rows only: the path typed with a lower-case drive letter,
        all lower case, or with `/` opens and is named `Sub/Flow.bot`; a
        `subst` drive onto the project folder is refused as outside (a
        boundary, not a defect).
  - [ ] macOS rows only, observation: a project added with its path typed
        in another case — record whether `Sub/Flow.bot` is refused as
        outside or opens (ОВ-2.2).
  - [ ] Observation: a `.BOT` file — record whether the dialog lists it
        (not on Linux, ОВ-3.1); it opens from the list or by a typed
        name, the tab is named `Upper.BOT`.
  - [ ] Observation: try to reload the window (Ctrl/Cmd+R) while the
        dialog is open; expected unreachable; if it reloads, record what
        a second **Open from disk…** does (ОВ-4.2).
  - [ ] A profile left by the previous build, if there is one (tabs and
        Recent with absolute paths): tabs restore and rebind to the path
        relative to the project and keep saving to the same file; a
        Recent entry with an absolute path opens and stays absolute;
        the same file opened by **Open from disk…** adds a relative
        entry next to it (ОВ-1.13).
  - [ ] Open in editor from the run console, for a finished run of the
        project's `flow.bot`: from the run header and from a node the
        same `flow.bot` tab opens or is activated (no new tab when the
        file is already open), the address has `file=flow.bot` plus
        `node` and `from`, the "from a run" banner shows. Observation,
        for a run of a file outside the project: a load-error tab with
        Retry and Close and the absolute `file` kept (ОВ-1.13).
- [ ] Removing a project leaves its filesystem untouched.

## Settings

- [ ] Adding an API key via Settings → API keys → Save persists across
      restart.
- [ ] If a shell env var of the same name is already set when the desktop
      launches, the Settings page shows the "shadowed by env" badge for
      that key.
- [ ] Deleting a key removes the badge and frees the keychain slot.

## Workflows

- [ ] A bot scaffolded by `iterion bots create` (or any shipped workflow under `bots/` / `examples/`) runs end-to-end with real-time event stream.
- [ ] A workflow that uses `claude_code` either succeeds (CLI installed)
      or fails with a clear error message (CLI missing).
- [ ] Worktree finalisation: a workflow with `worktree: auto` ends with a
      visible new branch on the chosen target.

## Lifecycle

- [ ] Closing the window while a run is in-flight triggers the 60s drain
      and flips the run to `failed_resumable`.
- [ ] `iterion resume --run-id …` (CLI) successfully resumes the run.
- [ ] WebSocket reconnects after macOS clamshell sleep (close lid 30s,
      open) — stream resumes without manual reload.

## Single-instance

- [ ] Launching a second instance from Finder/Dock surfaces the existing
      window and the second process exits silently.
- [ ] If the lockfile is stale (kill -9 the running process), the next
      launch acquires the lock cleanly.

## Auto-update

Only for a build with a configured `updaterPublicKeyHex`. A build without one must answer `updater: public key not configured` and download nothing.

- [ ] Help → Check for Updates… reports "up to date" when the running
      version equals the manifest's `version`.
- [ ] When pointing `ITERION_UPDATE_MANIFEST_URL` at a local manifest with
      a higher version, the Updates tab proposes the new version.
- [ ] Tampering with the manifest after signing is rejected with a clear
      error.
- [ ] Tampering with the artefact after signing is rejected (sha256 fail).
- [ ] After a successful download + verify, the binary is replaced
      atomically (no half-written `.app`/`.exe`/`.AppImage`).

## Cross-platform

- [ ] Run the smoke checklist on macOS arm64 + amd64.
- [ ] Run on Windows 11 + Windows 10.
- [ ] Run on Ubuntu 22.04 + Fedora latest from the AppImage.

## Release artefacts

- [ ] Tagging `vX.Y.Z` on a release branch produces 6 binaries + manifest +
      every `.sig` in the GitHub Release.
- [ ] Manifest URL `releases/latest/download/iterion-desktop-manifest.json`
      resolves to the new manifest.
