# Studio overview

**Status:** describes the local studio (`iterion studio`, and the same UI inside
the [desktop app](desktop.md)) on `main`; checked against `studio/src`
(`NavLinks.tsx`, `navAvailability.ts`, the Board, Dispatcher and launch views)
and the server's `server_info` flags. The cloud shell has a smaller sidebar and
is not described here. Screenshots and every editor feature are in the
[visual editor](visual-editor.md) page; the vocabulary is in
[Core concepts](core-concepts.md).

## One studio, one project

A studio server serves **one project folder**. The sidebar shows its name,
read-only, above the command launcher (`Ctrl+K`). Everything you see — the
editor's files, the Bots catalog, the Board, Runs, the Dispatcher — belongs to
that project, and its runs and cards are kept in the project's store
([where](where-iterion-keeps-data.md)).

- **Browser studio** (`iterion studio --dir <project>`): one server, one
  project. There is no project switcher; for another project start another
  studio and open it in its own tab or window. (`iterion studio --workspace`
  is the exception: one process hosts every registered project, each under its
  own `/x/<project-id>/` address — see the [CLI reference](cli-reference.md#iterion-studio).)
  A single-project server never changes its folder at run time: it answers
  `POST /api/projects/switch`, or `POST /api/projects` for another folder, and
  `DELETE /api/projects/{id}` of its own folder with `409`
  `project_switch_unsupported`, and leaves the registry untouched.
- **Desktop app:** pick the project in the welcome wizard. `Ctrl+P` (or the
  native menu) switches projects: the window reattaches to that project's own
  server and reloads, so every page follows.

## The sidebar

A page appears only when the server supports it, so the list you see can be
shorter than this one. **Sitemap**, at the bottom of the sidebar, lists exactly
the pages your server answers *to your account*: the same rule as the sidebar
(server features plus your role and active team).

| Group | Page | What it is for |
|---|---|---|
| — | **Home** | The start page: a *What's Next* entry, tiles for the other pages your server has, your project's `.bot` files and recent runs. |
| — | **What's Next** | A conversation with the `whats-next` bot ("Nexie"): it surveys the repo and the board, proposes what to do next and can create and dispatch cards. The same session is available from the assistant dock on every page ([assistant dock](assistant-dock.md)). A dot on the entry means it is waiting for your answer. |
| — | **Editor** | Author a bot: canvas, node inspector, source view and live diagnostics. Its start page lists the project's `.bot` files (built from the same places as the catalog, one row per bundle, capped at 500), **Open…**, **Open from disk…** (desktop app, local project only), **Import copy…** and your recent files. Open tabs fold under the entry. |
| — | **Runs** | Every run of this project, live and past: status, cost, duration, filters; open one for the run console (live graph, event log, diffs, commits, cost report). A badge counts runs paused for your input. **Insights** (button on this page, `/insights`) shows cost over time and per-workflow run counts, failure rates and durations. |
| — | **Bots** | The catalog: every bot you can launch, with its origin and *enabled* flag; **New bot** opens the guided builder. |
| Operate | **Board** | The project's kanban of cards. Cards become runs when a bot is assigned and the card is in a ready column. Where the server runs a dispatcher, its control bar carries a chip for the global dispatch limit and the headers of eligible columns carry one for the column's limit; both change the limit without opening **Settings** ([limit chips](dispatcher.md#the-saved-config)). **Refresh** re-reads every card from disk. Click a card to open its task panel on the right (the address becomes `/board?issue=<id>`); creating a card stays a dialog. The **Manage** menu opens the sub-pages Labels, Fields and **WEEEK sync…** (`/board/weeek`, [native tracker](native-tracker.md)). When a WEEEK binding exists, a status chip sits in the header (neutral *WEEEK sync on* / *off*, warning *needs attention*): it reads the binding state once when the board opens and on **Refresh**, never polls, and stays hidden on any failure. While a binding exists, a card whose WEEEK link carries a refused move shows a *WEEEK: move refused* badge (whichever board of the project its task stands on), and its task panel has a read-only **WEEEK** section on the Details tab. |
| Operate | **Pipelines** | A control-center view of *root* runs across all bots in four lanes (Opened, In progress, Needs attention, Closed); pending human reviews can be answered from a card there. Shares the Board's store. |
| Operate | **Dispatcher** | The loop that turns ready cards into runs: its settings, running issues, retry queue (each row has *Retry now* and *Remove from queue*), the *Won't dispatch* table and a neutral *Queued* block (cards that have a bot and wait for a free slot — not a refusal). Start, pause and stop it here; the control bar's global limit chip, the same as on the Board, changes how many runs it keeps at once without opening **Settings**. A *Did not start* panel lists cards whose launch failed before a run existed (for example a failing `after_create` hook). |
| Operate | **Automations** | Schedules, webhooks and triggers that launch runs without you. |
| Extend | **Marketplace** | Browse, install and publish `.botz` bundles and plugins. |
| Extend | **Plugins** | Installed plugins (rewriters, MCP servers, skills), enable/disable, and load failures ([plugins](plugins.md)). |
| Extend | **Skills** | Your local skill library, usable by name from any workflow ([skills](skills-library.md)). |
| Manage | **Secrets** | API keys and named secrets, sealed locally ([secrets](secrets.md)). |
| — | **Sitemap** | The list of every page this server answers. An unknown address shows **Page not found** with links to Home and the Sitemap — it no longer falls back to Home. |

Cloud-only pages (Integrations, Admin) and the Config editor appear only on a
server that has them. The Config editor also needs an account that can edit the
team's config shares (admin/owner, the `config_editor` role, or a super-admin),
and Integrations an active team in cloud mode, in the sidebar and in the
Sitemap alike. The sidebar's **Settings** button opens the Settings dialog: Backends
(the detected LLM credentials), Appearance and more.

### Bots versus the Editor's file list

They overlap on purpose, and show different things:

- **Bots** is the *catalog*: your own bots in this project — bundles with a manifest
  from `bots/`, `examples/` and `.botz/`, and the single `.bot` files in the project
  folder. Each row has an origin badge (Project, Project file); the number in the
  header counts the rows the page lists, and the Home *Bots* panel and the **Manage**
  dialog show the same set. Use it to *launch*, to read a bot's page, or to open its source.
  When the catalog fails to load, the Home panel shows a "Bot catalog unavailable"
  banner with a **Retry** button.
  The catalog and the Editor's list walk the roots by the same pruning rule
  (no hidden folders, `node_modules`, `testdata` or nested clones).
- The **Editor** lists *files*: it opens a path, edits it and saves it back.
  A **Project file** from the catalog has no bot page; it opens here.

### Open versus Import copy

- **Open… / `Ctrl+O`** picks a file from the project's lists (and examples), or opens
  any `.bot` file of the project by the path you type in *Open by path* — a file in
  `workflows/` or `docs/` that no list shows. Only workflow files open this way:
  any other path (a `.env`, a config, a `.bot.yaml`) is refused with
  `not_workflow_file` before the server reads it, so the Editor is no way to read
  the project's secrets. A recent-files entry the server refuses this way is removed
  from Recent when you open it, with a toast saying why. The tab is bound to that path, so
  **Save** writes over the original. If the list was cut at its cap, the picker
  says so (*Showing the first N files of M*).
- **Open from disk…** shows the operating system's file dialog, starting in the
  project folder and showing `.bot` files only, and opens the file you pick the
  way **Open…** does: the tab is bound to the file, so **Save** writes over the
  original. The tab and the Recent entry carry the file's path *inside the
  project* (as the file list names it), never the dialog's full path. From
  **File** the file replaces the document of the current tab, and the studio asks
  before discarding unsaved changes — after you have picked the file, and only
  if it will replace them; on the Editor start page it opens in a new tab. A file
  that is already open in a tab — the current one included — just brings that
  tab forward: nothing is read again, its unsaved changes stay and nothing asks
  you anything. While the server answers after you pick, the toolbar shows
  *Loading…*, and after 60 seconds without an answer the studio gives up with an
  *Open failed* toast and leaves the document as it was. The server, not
  the studio, decides what lies inside the project: a file outside it — another
  project's, or a link that points out of the project — is refused with
  `outside_project`, and the studio shows a warning that points to **Import
  copy…** and changes nothing. A name that is not a `.bot` is refused first, with
  `not_workflow_file`, even outside the project; its warning does not touch
  Recent. Cancelling the dialog does nothing, and a failed dialog shows an
  *Open from disk failed* toast. The item exists only in the desktop app on a
  local connection: a cloud connection and the browser studio do not show it,
  and it has no keyboard shortcut. **Open…** and **Ctrl+O** are unchanged.
- **Import copy from disk…** takes a file from *anywhere* on your disk, but only
  its text. The tab is unbound; the first save goes through **Save As** and
  creates a new project file — it never overwrites. It is also what **Open from
  disk…** points you to for a file outside the project.

Details in [visual editor → Saving a file](visual-editor.md#saving-a-file-from-the-studio).

## Scenario 1 — run a file by hand

Goal: take a `.bot` file and see it run.

1. **Editor → Open…** and pick the file (or use **Bots** → the bot → *Open in
   editor*). Fix anything the live diagnostics flag; **Save**.
2. Press **Run** (top right). If it is greyed out, the tooltip says why: no LLM
   credential detected (the warning icon beside it opens **Settings →
   Backends**), an unsaved empty buffer, or errors in the document.
3. The launch form (`/runs/new`) asks for the bot's variables, attachments and
   options (model, budget, sandbox, worktree). Press **Launch**.
4. The run console opens at `/runs/<id>`: a live graph, the event log, cost.
   A `human` node pauses the run and shows a form; answer it and the run goes on.
   The run also appears under **Runs**, and survives closing the tab.
5. When it ends, a bot that works in a `worktree: auto` checkout leaves its
   changes on a branch: review the diff and commits in the console and merge
   ([merge policy](merge-policy.md)).

From the **Bots** page, **Launch** on a bot's page skips steps 1–2.

## Scenario 2 — run a card from the board

Goal: hand a task to a bot through the Board and let the dispatcher run it.

1. **Board → + New issue.** Give it a title and a body (the bot reads both).
   To start the card in another column, open that column's **Column options**
   menu (⋮) and pick **New issue here…**: the same dialog opens with that
   column preselected in **State**, which you can still change. Grouped views
   (swimlanes) have no column menu.
2. **Assign a bot.** Set the **Assignee** (the name of one of your project's
   bots, such as `my-helper`) or the **Bot** field — in the New issue dialog, or
   later in the card's task panel (the fields save when you leave them; the Bot
   block has its own **Save**). *A card with
   neither is not run*: the zero-config dispatcher refuses to guess, and the card
   shows **⚠ no assignee — won't start**, plus a row in the Dispatcher's *Won't
   dispatch* table. An assignee that is not one of your bots (a person's name, a
   typo) is not run either: **⚠ no bot — won't start**.
3. **Move it to Ready** (drag the card to the Ready column). Ready and In progress are
   the columns the dispatcher takes cards from.
4. **A configured dispatcher launches Ready cards; start it.** Open **Dispatcher**. If it says *No
   dispatcher running*, press **Use default settings**: it builds the default
   configuration from your project's own bots (`bots/`) and starts it. A dispatcher that was
   configured before resumes by itself when the studio starts.
   With no dispatcher config at all, the studio launches Ready cards itself.
5. Within one poll (30 s by default) the card moves to **In progress** and shows
   a live run chip. Click it to open the run console; the run is also under
   **Runs**, and the console header says which card it came from.
6. When the run ends the card moves on and keeps a *Last run* record (status,
   error, a link to the run). A run that pauses for a human parks the card in
   *Awaiting input* until you answer.

If the card shows *did not start* instead, the launch failed before a run existed (a lifecycle hook such as `after_create` exited non-zero). There is no run console for it: the Details tab of the card's task panel (*Open log*) and the *Did not start* panel of the Runs and Dispatcher pages (*Show full error*) show the full error. The task panel counts identical failures in one row and, where the card is queued for a retry or the dispatcher gave up on it, offers *Retry launch*.

An open task panel follows the board: it re-reads the card every 5 s and shows the *Current run* and new *Did not start* records, and each field saves on its own when you leave it, sending only that field.

If a card created from the CLI or by an assistant does not show up, press
**Refresh**. Mechanics and settings: [dispatcher](dispatcher.md),
[native tracker](native-tracker.md).
