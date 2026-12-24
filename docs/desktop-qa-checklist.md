# Desktop — release QA matrix

This is the **per-platform sign-off sheet** the team walks before tagging a desktop release. It complements [desktop-qa.md](desktop-qa.md) (the developer-facing smoke checklist focused on AssetServer / runtime-injection regressions) by adding the user-facing scenarios and the assignment grid that says *who* tested *what* on *which platform*.

A release is QA-clean when every box below is ticked and every assignment row is signed off by a human.

## Platforms in scope

| Platform | Binary | Distribution | Owner |
|---|---|---|---|
| **macOS arm64** (Apple Silicon, 14+) | `iterion-desktop-darwin-universal.zip` (lipo'd) | GitHub Releases + brew cask | |
| **macOS amd64** (Intel, 14+) | same universal binary | GitHub Releases + brew cask | |
| **Windows 11** (64-bit) | `iterion-desktop-windows-amd64.exe` + `*-installer.exe` (NSIS) | GitHub Releases | |
| **Windows 10** (1809+, 64-bit) | same .exe | GitHub Releases | |
| **Ubuntu 22.04 LTS** | `iterion-desktop-linux-amd64.AppImage` + `*.deb` | GitHub Releases | |
| **Fedora 40+** | `iterion-desktop-linux-amd64.AppImage` (.deb not native; AppImage runs anywhere) | GitHub Releases | |

Multiple binaries (universal vs split, AppImage vs .deb) means the same scenario must be exercised against each delivery for that platform — the bundle, not the OS, is what can break.

## Scenarios

For every platform row, walk every scenario column. Mark `✓` (pass), `✗` (fail with bug ticket #), or `n/a` (not applicable).

### 1. Boot

- [ ] First-launch with no pre-existing config shows the Welcome wizard.
- [ ] Single-instance enforced (launching a second iterion-desktop focuses the existing window, doesn't spawn a duplicate).
- [ ] Window position + size restored from previous session (multi-monitor: re-centred if previous origin is off-screen).
- [ ] Normal dock/taskbar app presence works: the window can be focused/restored from the OS app icon and Quit exits cleanly. (No tray/menu-bar status-item requirement in v1.)
- [ ] `Help → About` shows the correct version + commit SHA + release notes URL.

### 2. Multi-project

- [ ] Open project A → switch to project B via the project switcher (Cmd+P / Ctrl+P).
- [ ] Project switch reloads the SPA, re-binds the WebSocket, invalidates the AssetServer proxy cache (no stale pages).
- [ ] Close project B → reopen → restored cleanly.
- [ ] Close all projects → Welcome wizard appears (or stays visible).
- [ ] With two projects open and the second focused on a non-home page (e.g. an open file in the editor), `Ctrl+R` / `Cmd+R` keeps the second tab focused, the tab order, and each project on the page it was on.
- [ ] With every editor tab closed, `Cmd/Ctrl+K` → **Open file…** opens the file picker; choosing a file that was deleted from disk opens no tab and removes it from Recent.
- [ ] **Open from disk…** (File menu and editor start page, local connection) shows the OS file dialog, so it is walked on **every platform row** — Windows, macOS and Linux — as one person on one host per pass, with the build under test ([desktop-qa.md](desktop-qa.md), Smoke). The steps below are the manual acceptance of the [feature test plan](features/desktop-open-file-dialog/spec/test-plan.md) (in Russian; its scenario ids are РП-6.1…РП-6.17, one per step here). A platform row's Multi-proj cell is signed only when every applicable step below has an outcome and none is `✗`.
  - **Before the pass.** Quit the desktop first (a quit with no run in flight stops the project daemons itself; answer *Yes* to stop them), so the daemons come from the build under test. Add projects A and B as local connections and, for step 10, a cloud connection; open panes from the **+** menu of the connection tab bar, *Open connection*. "Start pane" means no editor tab is selected (all tabs closed, or the **Editor** sidebar entry chosen). Judge *Save* outside the studio: the file's content or modification time changed.
  - **Fixture.** Each `.bot` is a copy of any workflow in `examples/`; it only has to open.

    | Path | What it is | Steps |
    |---|---|---|
    | Project A: `flow.bot`, `bots/loose.bot`, `Sub/Flow.bot`, `Sub/Other.bot`, `workflows/x.bot` | Project files; the Open… list names `flow.bot` and `bots/loose.bot` only | 1–4 |
    | `notes.txt`, `.env` in A | Not `.bot` | 6 |
    | Beside A, outside it: `Outside/Out.bot`, `Outside/.env` | Files outside the project | 5, 6, 8 |
    | In A: `Link.bot` → link to `Outside/Out.bot`; `Dir` → link to the folder `Sub` | Symbolic links (`ln -s`; on Windows `mklink`, `mklink /D` or `/J`, from an administrator console or with developer mode on) | 8 |
    | `Upper.BOT` in A | Upper-case extension | 14 |
    | Project B: a separate folder outside A with `b.bot` | Second local project | 9 |
    | Project C: folder `Sub/ProjC` inside A with `c.bot`, added as a third local connection | Nested project | 9 (part 4) |
    | A finished run of A's `flow.bot` | A run whose file is recorded by absolute path | 17 |

  - **Outcome of every step**: `✓` pass; `✗` fail (file it under *Bug filing* below); `not run` with the reason (for example, no right to create links); or `obs` — the step only records what happened and is not judged (steps 9 part 4, 13, 14, 15). The pass is done when every applicable step has an outcome and none is `✗`.
  - **Where**: steps 1–9 and 14–17 on every platform row; steps 10 and 11 once per release on any one platform (no OS dialog is involved); step 12 on Windows rows only; step 13 on macOS rows only; `n/a` elsewhere.
  - [ ] **1. Item and neighbours.** In a tab of A open **File**: the order is New, Open… (Ctrl+O), **Open from disk…** (no shortcut shown), Import copy from disk…, Open recent, Examples. Close every tab: the start pane has Open…, **Open from disk…** (with a tooltip), Import copy… in that order. Ctrl+O / Cmd+O opens the searchable picker and no OS dialog. Open `flow.bot` through **Open…**: a bound tab. Import a file through **Import copy from disk…**: an unbound tab whose first save goes through Save As.
  - [ ] **2. The dialog.** **File → Open from disk…** opens the OS dialog in the root of A. Windows and Linux: the only type is `Workflow files (*.bot)`, there is no "all files", the title is `Open workflow file`. macOS: no filter label or title is shown, and files that are not `.bot` are greyed out. Two files cannot be selected (Ctrl/Shift+click): one is. Cancel changes nothing.
  - [ ] **3. A file inside the project.** Start pane → **Open from disk…** → `Sub/Flow.bot` (not named by the Open… lists): a new tab `Flow.bot`. **File → Open recent**: the first entry is `Sub/Flow.bot` — relative to the project, `/` separators, no drive letter, no absolute prefix. Edit and Save (Ctrl/Cmd+S): no Save As window, `Sub/Flow.bot` is changed on disk, no new file appears. Then, in a tab with no unsaved changes, **File → Open from disk…** → `Sub/Other.bot`: no confirmation, the same tab now holds `Other.bot`, the tab count is unchanged; edit and Save writes `Sub/Other.bot`.
  - [ ] **4. A file that is already open; the confirmation.** Open `flow.bot` through Open…, edit without saving, go to the start pane, **Open from disk…** → `flow.bot`: the existing tab is active, the tab count is unchanged, the edit is still there, no confirmation, no message; Open recent has one `flow.bot` entry. Open `bots/loose.bot` through **Open from disk…** on the start pane, then through Open… from the list on the start pane: the same tab, the count unchanged. (Open… from the File menu still replaces the active tab's document, as before this feature — not a defect.) From the File menu, with an unsaved edit in the active tab, pick `workflows/x.bot` (open nowhere): the OS dialog closes first, and only then *Discard unsaved changes?* appears. Refuse: the edit and the document stay, `x.bot` is not opened, Recent gets no entry. Repeat and answer *Discard*: the document is replaced and Recent gains `workflows/x.bot`. With two tabs open and an unsaved edit in the active one, pick the other tab's file: that tab becomes active, no confirmation, the edit stays in the first tab.
  - [ ] **5. A file outside the project.** With `flow.bot` open, **File → Open from disk…** → `Outside/Out.bot`: a warning (not an error) naming `Out.bot`, saying it is outside the project and was not opened, and pointing to Import copy…. The tab, the document and the tab count are unchanged, Recent has no `Out.bot`, the file's content is shown nowhere, there is no confirmation. Repeat on the start pane: the same. **Import copy from disk…** → `Outside/Out.bot`: an unbound tab; Save goes through Save As.
  - [ ] **6. Not a `.bot`, typed by hand.** **Open from disk…**, type the full path of `notes.txt` of A into the file-name field (Linux: Ctrl+L shows the path field): a warning that it is not a workflow file, naming `notes.txt`, with no word about Recent; the document, the tabs and Recent are unchanged, the content is not shown. Repeat for `.env` of A and for `Outside/.env`: the same warning — for the outside file too, not "outside the project". Where the dialog refuses the name because of its filter (macOS greys out non-`.bot` files), record `not run: unreachable in the dialog`.
  - [ ] **7. Cancel.** With an unsaved edit, **File → Open from disk…** and Cancel: no confirmation, no message, the edit stays, the tab count and Recent are unchanged. Repeat with Esc and, where the dialog has one, its window-close button. Repeat on the start pane: nothing happens.
  - [ ] **8. Symbolic links** (`not run: no right to create links` if the OS refuses them). **Open from disk…** → `Link.bot` of A: the "outside the project" warning, as in step 5, nothing opened. **Open from disk…**, enter the `Dir` folder and pick `Flow.bot`: it opens, and the tab and the Recent entry name it `Sub/Flow.bot`, not `Dir/Flow.bot`.
  - [ ] **9. Two local projects, and a nested one.** Panes A and B open, A active. (1) In A, **File → Open from disk…**: the dialog opens in A's root; pick B's `b.bot`: the "outside the project" warning naming `b.bot`; A stays active with its documents unchanged; nothing opened in B (switch to B and look). (2) In B, **File → Open from disk…**: the dialog opens in B's root; pick `b.bot`: it opens in B and does not appear in A. (3) In B pick A's `flow.bot`: the "outside the project" warning, B's documents unchanged. (4) `obs` — open the pane of project C, then in A pick `Sub/ProjC/c.bot`: by the spec it opens in A, and the tab and Recent name it `Sub/ProjC/c.bot`, with no warning, because C's folder lies inside A's root. Record the result in ОВ-2.5; a difference from the letter of ФТ-8 is the owner's decision at acceptance.
  - [ ] **10. Cloud connection** (once, any platform). In a cloud connection's pane the File menu has no **Open from disk…**, with Open…, Import copy from disk… and Open recent in place; the start pane has no such button, with Open… and Import copy… in place. Back in a local pane the item and the button are there again.
  - [ ] **11. Browser studio** (once, any platform). Run the studio in a plain browser on A (`iterion studio`, [cli-reference.md](cli-reference.md)) and open the editor: File shows New, Open…, Import copy from disk…, Open recent, Examples; the start pane shows Open… and Import copy…; **Open from disk…** is nowhere. Ctrl+O, Open… and Import copy… work as before (the searchable picker, a bound tab, an unbound tab).
  - [ ] **12. Windows: case, separators, a substituted drive** (Windows rows only; A lies on a lettered drive, e.g. `C:\Work\ProjA`). **Open from disk…**, type the path of `Sub\Flow.bot` in three spellings in turn — a lower-case drive letter; the whole path in lower case; every separator `/`. Each time it opens, the tab and Recent name it `Sub/Flow.bot` with the directories spelled as on disk, and there is no "outside the project" warning. Boundary: `subst X: C:\Work\ProjA`, **Open from disk…**, type `X:\Sub\Flow.bot`: the "outside the project" warning, nothing opened — a boundary, not a defect. Remove the substitution afterwards (`subst X: /D`).
  - [ ] **13. macOS: case of the project root** (macOS rows only; `obs`). Add project A typing its folder path through Cmd+Shift+G in a different case than the folder's real name. If the OS returned the real spelling and the project is recorded with it, record `unreachable`. Otherwise **Open from disk…** → `Sub/Flow.bot`: by the spec, the "outside the project" warning and nothing opened. If it opened, that is not a defect: record the result in ОВ-2.2.
  - [ ] **14. Upper-case extension** (`obs` for the visibility). **Open from disk…** and look for `Upper.BOT` in the list: record whether it is visible (on Linux it is not — the filter pattern is case-sensitive, ОВ-3.1; on Windows and macOS record what you see). Pick it from the list or, where it is not listed, type the name by hand (Linux: Ctrl+L): it opens and the tab is named `Upper.BOT`.
  - [ ] **15. Reload with the dialog open** (`obs`). **File → Open from disk…** and, without closing the dialog, try to reload the window (Ctrl/Cmd+R, or the app menu's reload item if there is one). By the spec the window does not accept it: record `unreachable`. If it reloaded, choose **Open from disk…** again without closing the first dialog and record in ОВ-4.2 whether a second dialog opened and which call got which chosen file. Cancel the dialogs.
  - [ ] **16. A profile left by the build without the feature** (only if such a profile exists, with tabs and Recent from that build; do not wipe it). Start the build under test on it: the tabs are restored, a Recent entry of a deleted file is removed with the same toast as before, nothing is lost. (a) Select a tab named by an absolute path: it loads and is rebound to the path relative to the project, its label and address name that path, and edits made after loading save to the same file. (b) Open a Recent entry with an absolute path: the file opens — in the existing tab of that file if there is one, otherwise in a new tab with the relative path; the entry stays absolute. (c) Open the same file through **Open from disk…**: Recent now has two entries for it, the absolute and the relative one, and there are no more tabs than above (ОВ-1.13).
  - [ ] **17. Open in editor from the run console.** With a finished run of A's `flow.bot`: in the run header click the bot's name; a `flow.bot` tab opens, the address has `file=flow.bot` and `from=<run>`, the "from a run" banner is shown. Go back to the run, select a node and click *Open in editor* in the node header: the same tab is activated, the address has `file=flow.bot`, `node` and `from`, the node is highlighted in the editor, the tab count did not grow. Open `flow.bot` from the Open… list and repeat: the `flow.bot` tab is active, no new one, `node` and `from` in the address. `obs` — for a run of a file outside the project (if there is one) click *Open in editor*: a tab in the load-error state with Retry and Close, the address keeps the absolute `file`; record the result (ОВ-1.13).

### 3. Settings

- [ ] Open Settings; theme toggle persists across restart.
- [ ] API key entry → save → reopen Settings → key is masked but present.
- [ ] OS keychain integration: `security find-generic-password -s iterion-desktop` (macOS) / Credential Manager (Windows) / libsecret (Linux) shows the entry; deleting it from keychain unsets it in-app on next read.
- [ ] Telemetry opt-out (if surfaced) takes effect immediately.

### 4. Onboarding (Welcome wizard)

- [ ] CLI detection step finds installed `claude` and `codex` binaries when present. (Note: `claw` is in-process and has no external binary to detect.)
- [ ] Missing-CLI banner appears for absent binaries with a working install link.
- [ ] Wizard completes → main editor view loads with the selected backend pre-selected.

### 5. Run (workflow execution)

- [ ] Open a `main.bot` scaffolded by `iterion bots create` (or any shipped workflow, e.g. `bots/feature-dev/main.bot`).
- [ ] Click **Run** → live console renders events as they stream.
- [ ] Scrubber: drag back and forth across iterations; per-iteration node detail loads.
- [ ] Resume a paused run via the resume button — picks up from the checkpoint without re-running upstream.
- [ ] `worktree: auto` workflow: post-run, verify `final_branch` is created and (when current branch is clean) fast-forwarded; check `git branch -a | grep iterion/run/`.

### 6. Browser pane (PR 1-4)

- [ ] Workflow with a `tool` node emitting `[iterion] preview_url=…` opens the browser pane in passive iframe mode.
- [ ] Screenshots scrubber: drag the timeline; the pane shows the historic screenshot for that seq.
- [ ] Live mode (PR 4): a workflow with `browser_*` Playwright tools drives a host Chromium; the pane shows the live CDP feed.
- [ ] Browser session ends cleanly when the run finishes (no orphan Chromium processes; verify `pgrep -f chromium` after run completion).

### 7. Auto-update

Only for a build with a configured `updaterPublicKeyHex`. A build without one must answer `updater: public key not configured` in Settings → Updates and download nothing.

- [ ] Running version `vN-1` (the prior release).
- [ ] Manifest URL responds with current release JSON + `.sig`.
- [ ] App detects the new version on its periodic check (manual trigger via `Help → Check for updates` if surfaced).
- [ ] Signature verification passes (ECDSA P-384 against the `PublicKeyPEM` baked in from `cmd/iterion-desktop/updatesig`).
- [ ] Downloaded artefact SHA256 matches the manifest entry.
- [ ] App applies the update and relaunches.
- [ ] Post-relaunch, window state (size, position, maximised flag, current project) is preserved.
- [ ] Settings (API keys via keychain, theme) preserved.
- [ ] **Tampering check**: serve a manifest with a corrupted signature → app refuses the update (no silent fallback to the bad artefact).
- [ ] **Downgrade refused**: serve a manifest with a version *older* than current → app stays on current version.

### 8. Crash recovery

- [ ] Force-kill the app mid-run (`kill -9` / Task Manager / Force Quit).
- [ ] Relaunch → no corrupted run state; orphan run reconciliation marks the run as `failed_resumable` if it was in flight.
- [ ] Single-instance lockfile: stale lock from previous session is cleaned up on relaunch (no "another instance is already running" false positive).

### 9. Disconnect (network resilience)

- [ ] Start a long-running cloud-mode run.
- [ ] Drop network for 30s (turn off WiFi / use a network namespace / unplug Ethernet).
- [ ] Reconnect → app reconnects to the WebSocket; the event stream catches up.
- [ ] No duplicate events post-reconnect (the studio's event de-dup by seq holds).

### 10. Distribution-specific

**macOS**:
- [ ] `.app` opens via Gatekeeper without the "unidentified developer" warning (post-notarization).
- [ ] `xattr -p com.apple.quarantine /Applications/Iterion.app` → no quarantine flag after first run.
- [ ] Universal binary runs natively on both Intel and Apple Silicon (`file Contents/MacOS/iterion-desktop` → "Mach-O universal binary with 2 architectures").

**Windows**:
- [ ] SmartScreen does not block the .exe after download (post-Authenticode signing + reputation warmup).
- [ ] NSIS installer creates Start Menu shortcut + uninstaller.
- [ ] After install, `iterion.exe` sits next to `iterion-desktop.exe` and `iterion.exe --version` matches the desktop; `iterion.exe __mcp-board` starts.
- [ ] Uninstall removes both binaries + Start Menu entry; user data in `%APPDATA%/iterion-desktop/` is preserved (or removed per uninstaller policy).

**Linux (Ubuntu)**:
- [ ] `chmod +x iterion-desktop-linux-amd64.AppImage && ./iterion-desktop-linux-amd64.AppImage` runs without prompting for fuse.
- [ ] `sudo dpkg -i iterion-desktop_*.deb` installs to `/usr/local/bin`; postinst refreshes desktop-database + icon-cache.
- [ ] `sudo dpkg -r iterion-desktop` removes cleanly; postrm refreshes desktop-database.

**Linux (Fedora)**:
- [ ] AppImage runs (Fedora doesn't ship `libfuse2` by default; `dnf install fuse-libs` may be needed; verify the error path is clear).

## Assignment grid

Fill in tester name + date for each (platform, scenario) cell. A row is complete when every scenario is signed off.

|  | Boot | Multi-proj | Settings | Onboarding | Run | Browser | Auto-update | Crash | Disconnect | Dist-specific |
|---|---|---|---|---|---|---|---|---|---|---|
| macOS arm64 | | | | | | | | | | |
| macOS amd64 | | | | | | | | | | |
| Windows 11 | | | | | | | | | | |
| Windows 10 | | | | | | | | | | |
| Ubuntu 22.04 | | | | | | | | | | |
| Fedora 40+ | | | | | | | | | | |

The Multi-proj cell of a row includes the **Open from disk…** steps of scenario 2 (its steps 10 and 11 are done once per release on any one row; step 12 only on the Windows rows, step 13 only on the macOS rows).

## Bug filing

Failures get a GitHub issue with the label `desktop-qa` and the failing platform + scenario in the title. Block the release on any P0/P1 (data loss, crash on first launch, auto-update bricks the install). P2 (cosmetic, single-platform niceties) can ship as a known issue with a target patch release.

## What's not here

- Performance benchmarks (cold-start time, memory at idle) — covered by [desktop-qa.md](desktop-qa.md) when it grows.
- Localisation / i18n — out of v1.0 scope.
- Accessibility audit (VoiceOver, NVDA, Orca) — should be added before v1.1.

## After the release

- Update [desktop-distribution.md](desktop-distribution.md) with the new manifest hash and any cert-rotation notes.
- File any deferred bugs as `desktop-v1.1-target` to keep the next release planning visible.
- Capture lessons learned in this file's history — what scenario the matrix missed, what bug snuck through; that's how the matrix improves.
