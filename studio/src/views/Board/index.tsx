// BoardView — the kanban orchestrator. Wires the board/ concern modules
// together: data (useBoardData), filters + saved views (useBoardFilters →
// BoardFilterBar), dispatcher overlay (useDispatcherPoll), per-column
// derivations (useBoardColumns/useSwimlanes), selection + drag-drop + undo,
// column management (useColumnManagement → ColumnDialogHost), issue creation
// and deletion (useIssueActions → IssueModalHost), the task panel that shows
// and edits an existing issue (taskPanel/, opened by the `issue` URL
// parameter), bulk actions and keyboard shortcuts.

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { useLocation, useSearch } from "wouter";

import { cancelIssue } from "@/api/dispatcher";
import { resetPipelineTask } from "@/api/pipelineBoards";
import { resumeRun } from "@/api/runs";
import DispatcherControlBar from "@/components/shared/DispatcherControlBar";
import TrackerErrorBanner from "@/components/shared/TrackerErrorBanner";
import { useHeaderSlot } from "@/components/shared/useHeaderSlot";
import ColumnLimitControl from "@/components/Dispatcher/ColumnLimitControl";
import SettingsDrawer from "@/components/Dispatcher/SettingsDrawer";
import { refreshDispatcherConfig } from "@/components/Dispatcher/useQuickLimit";
import { InlineBanner } from "@/components/ui/InlineBanner";
import { useBoardKeyboard } from "@/hooks/useBoardKeyboard";
import { useConfirm } from "@/hooks/useConfirm";
import { useServerInfoStore } from "@/store/serverInfo";
import { useUIStore } from "@/store/ui";

import { BoardKeyboardHelp } from "./BoardKeyboardHelp";
import { SelectionToolbar } from "./SelectionToolbar";
import { BoardColumnsArea } from "./board/BoardColumnsArea";
import { BoardFilterBar } from "./board/BoardFilterBar";
import { BoardHeaderActions } from "./board/BoardHeaderActions";
import { BoardSkeleton } from "./board/BoardSkeleton";
import { ColumnDialogHost } from "./board/ColumnDialogHost";
import { EmptyBoard } from "./board/EmptyBoard";
import { EmptyBoardBanner } from "./board/EmptyBoardBanner";
import { IssueModalHost } from "./board/IssueModalHost";
import type { NativeIssue, NativeState } from "@/api/native";
import { isDispatchable } from "./board/boardSort";
import { useBoardBulkActions } from "./board/useBoardBulkActions";
import { useBoardColumns } from "./board/useBoardColumns";
import { BOARD_DATA_KEY, useBoardData } from "./board/useBoardData";
import { useBoardDragDrop } from "./board/useBoardDragDrop";
import { useBoardFilters } from "./board/useBoardFilters";
import { useBoardSelection } from "./board/useBoardSelection";
import { useColumnManagement } from "./board/useColumnManagement";
import { useDispatcherPoll } from "./board/useDispatcherPoll";
import { useIssueActions } from "./board/useIssueActions";
import { useSwimlanes } from "./board/useSwimlanes";
import { useTabBadge } from "./board/useTabBadge";
import { sameIssueRef } from "./taskPanel/Relations";
import TaskPanel from "./taskPanel/TaskPanel";
import type { UnavailableReason } from "./taskPanel/useTaskPanelIssue";
import {
  useTransitionHistory,
  useUndoKeyboardShortcut,
} from "./board/useUndoTransitions";
import {
  WEEEK_PAGE_PATH,
  WeeekReadingContext,
  WeeekStatusChip,
  readingOf,
} from "./weeek/boardEntry";
import { weeekStatus } from "./weeek/statusStore";
import { useWeeekAccess, useWeeekStatus } from "./weeek/useWeeekStatus";

/** The limit chip of a column's header; the control itself knows whether the
 *  column has one. */
function renderColumnLimit(state: NativeState) {
  return (
    <ColumnLimitControl
      name={state.name}
      label={state.display ?? state.name}
      eligible={!!state.eligible}
    />
  );
}

export default function BoardView() {
  const [, setLocation] = useLocation();
  const search = useSearch();
  const { focusFromUrl, issueParam } = useMemo(() => {
    const p = new URLSearchParams(search);
    return { focusFromUrl: p.get("focus"), issueParam: p.get("issue") };
  }, [search]);
  // The address is the ONE source of "which issue is open" (FT-7): every change
  // of its parameters replaces the history entry (Back leaves the page, it does
  // not close the panel) and keeps the parameters it does not own.
  const searchRef = useRef(search);
  searchRef.current = search;
  const updateParams = useCallback(
    (mutate: (p: URLSearchParams) => void) => {
      const next = new URLSearchParams(searchRef.current);
      mutate(next);
      const qs = next.toString();
      searchRef.current = qs;
      setLocation(`/board${qs ? `?${qs}` : ""}`, { replace: true });
    },
    [setLocation],
  );

  const { board, issues, setIssues, loading, error, setError, refresh, forceRefresh } =
    useBoardData();

  const queryClient = useQueryClient();
  const [settingsOpen, setSettingsOpen] = useState(false);
  const [helpOpen, setHelpOpen] = useState(false);

  // Filter/sort/group + saved-view ("views bar") state. filters.onLabelToggle
  // is the single toggle used by both the filter strip and card-level chips.
  const filters = useBoardFilters({ refresh });

  const addToast = useUIStore((s) => s.addToast);
  const { confirm, dialog: confirmDialog } = useConfirm();

  // Poll the dispatcher snapshot every 2s so each card can show a
  // running/retrying badge + cancel button. When the active (running +
  // retrying) set changes the hook re-fetches issues via setIssues so a
  // dispatched card actually moves columns instead of stranding.
  // The dispatcher (`iterion dispatch`) is a self-hosted feature; in cloud
  // mode it's disabled and its /api/v1/dispatcher/* endpoints aren't wired.
  // Gate every dispatcher surface on this so the board doesn't surface a
  // scary "Can't reach the dispatcher API" for a feature that's simply off.
  const dispatcherEnabled = useServerInfoStore((s) => s.info?.dispatcher_enabled ?? false);
  const {
    runningByIssue,
    retryingByIssue,
    skipByIssue,
    trackerError,
    dispatcherPaused,
  } = useDispatcherPoll(setIssues, dispatcherEnabled);

  const onCancelRun = useCallback(
    async (issueID: string) => {
      try {
        await cancelIssue(issueID);
      } catch (e) {
        setError(e instanceof Error ? e.message : String(e));
      }
    },
    [setError],
  );

  // "bot source changed" refusal: the two explicit ways out. Never automatic —
  // force only on the operator's click.
  const onForceResume = useCallback(
    async (issueID: string) => {
      const iss = issues.find((i) => i.id === issueID);
      if (!iss?.last_run_id) return;
      if (
        !(await confirm({
          title: "Continue with the new bot version?",
          message:
            "The run resumes from its checkpoint with the new workflow source (resume --force).",
          confirmLabel: "Continue (force)",
        }))
      )
        return;
      try {
        await resumeRun(iss.last_run_id, { force: true });
        await refresh();
      } catch (e) {
        setError(e instanceof Error ? e.message : String(e));
      }
    },
    [issues, confirm, refresh, setError],
  );

  const onRestartFresh = useCallback(
    async (issueID: string) => {
      if (
        !(await confirm({
          title: "Start over?",
          message:
            "The card stops pointing at its last run, so the next launch starts from the beginning instead of resuming that checkpoint. The run itself is kept: its history, artifacts and logs stay readable in the run console.",
          confirmLabel: "Start over",
          confirmVariant: "danger",
        }))
      )
        return;
      try {
        await resetPipelineTask(issueID, { fresh: true });
        await refresh();
      } catch (e) {
        setError(e instanceof Error ? e.message : String(e));
      }
    },
    [confirm, refresh, setError],
  );

  // Derived per-column data (filter → group-by-state → sort + the
  // flat issue-id sequence used for shift-click range selection).
  const { filteredIssues, byState, flatIssueIds, allLabels, allAssignees, allBots } =
    useBoardColumns({
      board,
      issues,
      searchQuery: filters.searchQuery,
      labelFilter: filters.labelFilter,
      assigneeFilter: filters.assigneeFilter,
      botFilter: filters.botFilter,
      sortMode: filters.sortMode,
      repoScope: filters.repoScope,
      includeUnlinked: filters.includeUnlinked,
    });

  // Swimlanes: null when grouping is off (flat board), else the per-lane
  // grouping of the same filtered issues.
  const swimlanes = useSwimlanes({
    board,
    filteredIssues,
    groupMode: filters.groupMode,
    sortMode: filters.sortMode,
  });

  // Column (state) management: header menu + reorder drag + add/edit/
  // delete dialogs. Mutations refresh the board+issues afterward.
  const columns = useColumnManagement({ board, issues, refresh });

  // Multi-selection state + click/drag-start selection logic.
  const {
    selectedIds,
    setSelectedIds,
    setAnchorId,
    anchorId,
    setSingleSelection,
    toggleSelection,
    selectAllVisible,
    selectColumn,
    onCardClick,
    onCardDragStart,
  } = useBoardSelection({ filteredIssues, flatIssueIds, byState });

  // ----- the task panel ----------------------------------------------------
  // The panel shows the issue the `issue` parameter names (a full id, a bare
  // uuid or a prefix; the studio writes the full id). It is mounted only once
  // the board is loaded and not empty; until then the parameter is not touched.
  const panelOpen = !!issueParam && !!board && issues.length > 0;
  const panelSeed: NativeIssue | null = useMemo(
    () => (issueParam ? (issues.find((i) => sameIssueRef(issueParam, i.id)) ?? null) : null),
    [issueParam, issues],
  );
  const [panelFocusRequest, setPanelFocusRequest] = useState(0);
  const [refreshSignal, setRefreshSignal] = useState(0);
  const [reloadSignal, setReloadSignal] = useState(0);
  const boardAreaRef = useRef<HTMLDivElement | null>(null);
  const lastParamRef = useRef<string | null>(null);

  const openPanel = useCallback(
    (id: string, opts?: { focusPanel?: boolean }) => {
      if (opts?.focusPanel) setPanelFocusRequest((n) => n + 1);
      updateParams((p) => p.set("issue", id));
    },
    [updateParams],
  );

  // After closing, the focus goes back to the title button of the card the
  // panel showed when the board still has it, else to the board area.
  const focusCardOf = useCallback((id: string | null) => {
    window.setTimeout(() => {
      if (id) {
        const cards = document.querySelectorAll<HTMLElement>("[data-issue-card]");
        for (const card of cards) {
          if (card.dataset.issueId === id) {
            const title = card.querySelector<HTMLElement>("[data-issue-title]");
            if (title) {
              title.focus();
              return;
            }
          }
        }
      }
      boardAreaRef.current?.focus();
    }, 0);
  }, []);

  const closePanel = useCallback(() => {
    const shown = issueParam ? issues.find((i) => sameIssueRef(issueParam, i.id)) : null;
    lastParamRef.current = null;
    setPanelFocusRequest(0);
    updateParams((p) => p.delete("issue"));
    focusCardOf(shown?.id ?? null);
  }, [issueParam, issues, updateParams, focusCardOf]);

  // The panel found the issue under its full id: the address is rewritten, and
  // that rewrite is not a navigation (it must not redo the selection).
  const onPanelResolved = useCallback(
    (fullId: string) => {
      lastParamRef.current = fullId;
      updateParams((p) => p.set("issue", fullId));
    },
    [updateParams],
  );

  // An address that names no issue (404) or several (400): the board without a
  // panel, the parameter removed, and a message in the board's error banner.
  const onPanelUnavailable = useCallback(
    (reason: UnavailableReason, requested: string) => {
      lastParamRef.current = null;
      setPanelFocusRequest(0);
      updateParams((p) => p.delete("issue"));
      setError(
        reason === "not_found"
          ? `Issue ${requested} does not exist`
          : `Issue id ${requested} matches more than one issue`,
      );
    },
    [updateParams, setError],
  );

  // Opening or switching the issue in the panel — a click, ↑/↓, a link, the
  // address — makes it the ONLY selected card when the board shows it, and
  // clears the selection when the filters hide it (else Delete or ←/→ would
  // act on another card while the panel shows this one). Runs once per new
  // value of the parameter. An address that also carries `focus` selects the
  // card of `focus` instead (the effect below), so the issue does not.
  useEffect(() => {
    if (!issueParam) {
      lastParamRef.current = null;
      return;
    }
    if (!board) return;
    if (lastParamRef.current === issueParam) return;
    lastParamRef.current = issueParam;
    if (focusFromUrl && issues.some((i) => i.id === focusFromUrl)) return;
    const match = issues.find((i) => sameIssueRef(issueParam, i.id));
    setSingleSelection(match && flatIssueIds.includes(match.id) ? match.id : null);
  }, [issueParam, focusFromUrl, board, issues, flatIssueIds, setSingleSelection]);

  // Apply the ?focus=<issueID> deep-link from the Dispatcher view's
  // retry-queue rows. Runs once after issues load so the auto-selected
  // card is actually present in state. It removes ONLY `focus` from the
  // address (the `issue` parameter stays) so a hard reload doesn't re-focus
  // on an issue the user has since moved on from. With both parameters the
  // issue opens and the card of `focus` is the selected one.
  useEffect(() => {
    if (!focusFromUrl) return;
    if (issues.length === 0) return;
    const match = issues.find((i) => i.id === focusFromUrl);
    if (!match) return;
    setSingleSelection(match.id);
    updateParams((p) => p.delete("focus"));
  }, [focusFromUrl, issues, updateParams, setSingleSelection]);

  // Mirror eligible-state counts into the browser tab title so a pinned
  // board surfaces new ready/in-progress work without focusing the tab.
  useTabBadge({ board, byState });

  // Bounded transition history (Ctrl+Z target). The keyboard shortcut
  // itself is wired below, AFTER onDrop exists — splitting the history
  // ref from the undo handler is what breaks the dragDrop↔undo cycle.
  const { recordTransition, historyRef } = useTransitionHistory();

  const panelMatches = useCallback(
    (id: string) => !!issueParam && sameIssueRef(issueParam, id),
    [issueParam],
  );
  const { onDrop, onColumnDrop } = useBoardDragDrop({
    setIssues,
    setError,
    recordTransition,
    // A transition of the issue the panel shows: the panel re-reads it.
    onTransitioned: (id) => {
      if (panelMatches(id)) setReloadSignal((n) => n + 1);
    },
  });

  // A deletion made in this tab closes the panel that showed the issue.
  const onIssueDeleted = useCallback(
    (id: string) => {
      if (!panelMatches(id)) return;
      lastParamRef.current = null;
      setPanelFocusRequest(0);
      updateParams((p) => p.delete("issue"));
      focusCardOf(null);
    },
    [panelMatches, updateParams, focusCardOf],
  );

  // "New issue" state + create and delete.
  const {
    creating,
    setCreating,
    createState,
    openCreateIn,
    onCreate,
    deleteWithConfirm,
    onDelete,
  } = useIssueActions({
    refresh,
    setError,
    confirm,
    setSelectedIds,
    setAnchorId,
    onDeleted: onIssueDeleted,
  });

  const modalOpen = creating || helpOpen || settingsOpen;
  useUndoKeyboardShortcut({ historyRef, onDrop, modalOpen });

  // The staging/dispatch lane: the first eligible, non-terminal state
  // (the "Let's go"/ready column). The dispatcher claims from it when
  // enabled; otherwise cards staged here launch their assigned bot.
  // Falls back to "ready" for boards that haven't flagged eligibility.
  const dispatchState = useMemo(
    () => board?.states.find((s) => s.eligible && !s.terminal)?.name ?? "ready",
    [board],
  );
  const selectedIssues = useMemo(
    () => issues.filter((i) => selectedIds.has(i.id)),
    [issues, selectedIds],
  );
  // Offer the "Repository" swimlane grouping only when some card is
  // forge-linked (carries external.repo).
  const hasRepoLinks = useMemo(
    () => issues.some((i) => !!i.external?.repo),
    [issues],
  );
  const allSelectedDispatchable =
    selectedIssues.length > 0 && selectedIssues.every((i) => isDispatchable(i.state));

  const {
    onBulkDispatch,
    onBulkMove,
    onBulkPriority,
    onBulkAssignee,
    onBulkToggleLabel,
    onBulkDelete,
  } = useBoardBulkActions({
    board,
    selectedIssues,
    dispatchState,
    dispatcherEnabled,
    onDrop,
    refresh,
    setError,
    setSingleSelection,
    addToast,
    confirm,
    setLocation,
    onDeleted: onIssueDeleted,
  });

  useBoardKeyboard({
    board,
    byState,
    selectedId: anchorId,
    modalOpen,
    panelOpen,
    onClosePanel: closePanel,
    // ↑/↓ select the neighbour; an open panel follows it (focus stays on the
    // board). null (Esc) only clears the selection.
    onSelect: (id) => {
      setSingleSelection(id);
      if (id && panelOpen) openPanel(id);
    },
    onToggleSelect: toggleSelection,
    onSelectAllVisible: selectAllVisible,
    onCreate: () => setCreating(true),
    // Enter / e: the selected (anchor) issue in the panel, focus on the panel.
    onEdit: (id) => {
      const iss = issues.find((i) => i.id === id);
      if (iss) openPanel(iss.id, { focusPanel: true });
    },
    onDelete: (id) => void onDelete(id),
    onTransition: (id, toState) => void onDrop(id, toState),
    onShowHelp: () => setHelpOpen((v) => !v),
  });

  // The one shared reading of the WEEEK binding state (the sync page polls the
  // same store): read once when the board opens and again on "Refresh", never
  // polled here. The header chip, the card badges and the card window's
  // section all derive from it, so they never multiply requests.
  const weeekAccess = useWeeekAccess();
  const weeekSnap = useWeeekStatus(weeekAccess.key, { poll: false });
  const weeekReading = useMemo(
    () => readingOf(weeekSnap, weeekAccess.key),
    [weeekSnap, weeekAccess.key],
  );

  useHeaderSlot({
    left: (
      <span className="flex items-center gap-2">
        <span className="text-xs font-medium text-fg-default">Board</span>
        <WeeekStatusChip snap={weeekSnap} keyOfBinding={weeekAccess.key} />
      </span>
    ),
    right: board ? (
      <BoardHeaderActions
        onManageLabels={() => setLocation("/board/labels")}
        onManageFields={() => setLocation("/board/fields")}
        onWeeekSync={() => setLocation(WEEEK_PAGE_PATH)}
        onAddColumn={columns.openAddColumn}
        onRefresh={() => {
          void forceRefresh();
          setRefreshSignal((n) => n + 1);
          void weeekStatus.read();
        }}
        onNewIssue={() => setCreating(true)}
      />
    ) : null,
  });

  if (loading) {
    return <BoardSkeleton />;
  }
  if (!board) {
    return <EmptyBoard kind="missing" error={error} onRetry={() => void forceRefresh()} />;
  }

  return (
    <WeeekReadingContext.Provider value={weeekReading}>
    <div className="h-full min-h-0 w-full min-w-0 flex overflow-clip">
      {/* Everything the page shows narrows beside the panel — the dispatcher
          bar, warnings, filters, selection bar and columns; the columns that
          no longer fit scroll horizontally as before. */}
      <div
        ref={boardAreaRef}
        tabIndex={-1}
        data-board-area
        className="h-full min-h-0 min-w-0 flex-1 flex flex-col overflow-clip outline-none"
      >
      {dispatcherEnabled && (
        <DispatcherControlBar onOpenSettings={() => setSettingsOpen(true)} />
      )}
      <SettingsDrawer
        open={settingsOpen}
        onClose={() => setSettingsOpen(false)}
        onSaved={() => {
          void refresh();
          void refreshDispatcherConfig(queryClient);
        }}
      />

      {error && <InlineBanner tone="danger">{error}</InlineBanner>}
      {trackerError && (
        <TrackerErrorBanner
          tracker={trackerError.tracker}
          message={trackerError.message}
        />
      )}
      {dispatcherEnabled && dispatcherPaused && (
        <InlineBanner tone="warning" title="Dispatcher paused">
          New issues won't be dispatched until you resume from the toolbar
          above. In-flight runs continue unaffected.
        </InlineBanner>
      )}

      <BoardFilterBar
        filters={filters}
        board={board}
        allLabels={allLabels}
        allAssignees={allAssignees}
        allBots={allBots}
        total={issues.length}
        filtered={filteredIssues.length}
        hasRepoLinks={hasRepoLinks}
      />

      {issues.length === 0 && (
        <EmptyBoardBanner onCreate={() => setCreating(true)} />
      )}
      {selectedIds.size > 0 && (
        <SelectionToolbar
          count={selectedIds.size}
          board={board}
          allLabels={allLabels}
          allAssignees={allAssignees}
          selectedIssues={selectedIssues}
          allSelectedDispatchable={allSelectedDispatchable}
          onDispatch={() => void onBulkDispatch()}
          onMove={(s) => void onBulkMove(s)}
          onPriority={onBulkPriority}
          onAssignee={onBulkAssignee}
          onToggleLabel={onBulkToggleLabel}
          onDelete={() => void onBulkDelete()}
          onClear={() => setSingleSelection(null)}
        />
      )}

      <BoardColumnsArea
        board={board}
        byState={byState}
        swimlanes={swimlanes}
        selectedIds={selectedIds}
        runningByIssue={runningByIssue}
        retryingByIssue={retryingByIssue}
        skipByIssue={skipByIssue}
        dispatcherPaused={dispatcherPaused}
        activeLabels={filters.labelFilter}
        columns={columns}
        renderColumnLimit={dispatcherEnabled ? renderColumnLimit : undefined}
        onCreateInColumn={openCreateIn}
        onColumnDrop={onColumnDrop}
        onCardClick={onCardClick}
        onCardDragStart={onCardDragStart}
        // A card opened by a click, a double click or its title: shown in the
        // panel (a click on the issue already shown changes nothing).
        onOpenCard={(iss) => openPanel(iss.id)}
        onSelectColumn={selectColumn}
        onLabelToggle={filters.onLabelToggle}
        onCancelRun={onCancelRun}
        onForceResume={onForceResume}
        onRestartFresh={onRestartFresh}
        onOpenRun={(runId) => setLocation(`/runs/${encodeURIComponent(runId)}`)}
        onClearSelection={() => setSingleSelection(null)}
      />

      </div>

      {panelOpen && issueParam && (
        <TaskPanel
          issueId={issueParam}
          seed={panelSeed}
          board={board}
          boardIssues={issues}
          allAssignees={allAssignees}
          focusRequest={panelFocusRequest}
          refreshSignal={refreshSignal}
          reloadSignal={reloadSignal}
          onClose={closePanel}
          onResolved={onPanelResolved}
          onUnavailable={onPanelUnavailable}
          onOpenIssue={(id) => openPanel(id, { focusPanel: true })}
          onIssueWritten={(iss) =>
            setIssues((cur) => cur.map((i) => (i.id === iss.id ? iss : i)))
          }
          onStaleWriteFailed={(message) => setError(message)}
          retryingByIssue={retryingByIssue}
          dispatcherPaused={dispatcherPaused}
          // Not refresh(): that would clear the banner a refusal was just put in.
          onRunActionSettled={() =>
            void queryClient.invalidateQueries({ queryKey: BOARD_DATA_KEY })
          }
          transition={(id, to, reportError) => onDrop(id, to, { reportError })}
          dispatchIssue={async (id, reportError) => {
            const ok = await onDrop(id, dispatchState, { reportError });
            if (ok) {
              addToast(dispatcherEnabled ? "Dispatched 1 issue" : "Staged 1 issue", "success");
            }
            return ok;
          }}
          deleteIssue={deleteWithConfirm}
        />
      )}

      <IssueModalHost
        board={board}
        creating={creating}
        createState={createState}
        allAssignees={allAssignees}
        onCreate={onCreate}
        onCloseCreate={() => setCreating(false)}
      />
      <ColumnDialogHost board={board} columns={columns} />
      {confirmDialog}
      {helpOpen && <BoardKeyboardHelp onClose={() => setHelpOpen(false)} />}
    </div>
    </WeeekReadingContext.Provider>
  );
}
