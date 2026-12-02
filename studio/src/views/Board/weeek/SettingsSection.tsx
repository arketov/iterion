// The settings blocks of the WEEEK sync screen — "Project and board", "Column
// map", "Entry state and interval" and "Actions" — and the layer of edits that
// holds what the operator typed over the saved settings (spec/screens.md,
// "Слой правок", "Состояния экрана", "Ошибки операций", "Повторы и
// параллельность").
//
// What this component owns:
//   - the mode: a summary (a binding exists), the form over a binding
//     ("Edit settings"), the creation form (no binding), locked (no token);
//   - the edits: a field is the operator's edit when there is one, else the
//     saved value, so a poll never erases or blinks what was typed; edits live
//     in memory only and are dropped when the page or the team changes;
//   - the warning when the saved settings changed elsewhere meanwhile;
//   - the confirmations D1 (first enable), D2 (address change), D3 (unbind),
//     D5 (discard); D4 (delete the token) belongs to the token block;
//   - the requests R6–R10 through the shared store, one at a time, and where
//     each failure is shown (above the form, at the field or row, in "Actions").
// The lists (R3–R5, the native board's states) come from `useSettingsLists`.

import { useCallback, useEffect, useMemo, useRef, useState } from "react";

import {
  createWeeekBinding,
  deleteWeeekBinding,
  disableWeeekBinding,
  enableWeeekBinding,
  replaceWeeekSettings,
  type WeeekFailure,
  type WeeekStateDocument,
  type WeeekViolation,
} from "@/api/weeek";
import { InlineBanner } from "@/components/ui/InlineBanner";
import { useConfirm } from "@/hooks/useConfirm";
import { ActionsBlock, type ActionNotice, type PendingAction } from "./ActionsBlock";
import { AddressBlock, boardName, type BlockMode } from "./AddressBlock";
import { EntryIntervalBlock } from "./EntryIntervalBlock";
import { failureText, type FailureText } from "./errorText";
import { MapBlock } from "./MapBlock";
import {
  addressChanged,
  applyEdits,
  buildSettings,
  checkRows,
  columnLabel,
  DEFAULT_ENTRY_STATE,
  isDirty,
  placeViolations,
  rowsInvalid,
  sameSettings,
  savedValues,
  violationLine,
  type DraftRow,
  type SettingsEdits,
  type SettingsValues,
} from "./settingsModel";
import type { WeeekStatusStore } from "./statusStore";
import { t } from "./texts";
import { useSettingsLists } from "./useSettingsLists";

export interface SettingsSectionProps {
  doc: WeeekStateDocument;
  /** The binding key: the team id, or "local". */
  teamKey: string;
  canManage: boolean;
  store: WeeekStatusStore;
  /** Raise the counter to enter the form with focus on the project list ("Change project or board"). */
  addressSignal?: number;
  /** Another request of the page runs (the banner's "Resume sync"). */
  externalBusy?: boolean;
  /** Unsaved edits exist (the banner's "Resume sync" is unavailable then). */
  onDirtyChange?: (dirty: boolean) => void;
  /** A request of this section runs. */
  onPendingChange?: (pending: boolean) => void;
  /** The token block must get focus (409 token_not_set). */
  onFocusToken?: () => void;
}

function clearColumns(rows: DraftRow[]): DraftRow[] {
  return rows.map((r) => ({ ...r, columnId: null }));
}

export function SettingsSection({
  doc,
  teamKey,
  canManage,
  store,
  addressSignal = 0,
  externalBusy = false,
  onDirtyChange,
  onPendingChange,
  onFocusToken,
}: SettingsSectionProps) {
  const binding = doc.binding;
  const hasBinding = binding !== null;
  const lists = useSettingsLists(teamKey);
  const { loadProjects, loadBoards, loadColumns, loadStates, clearBoards, clearColumns: dropColumns, reset } = lists;
  const { confirm, dialog } = useConfirm();

  const [editing, setEditing] = useState(false);
  const [edits, setEdits] = useState<SettingsEdits>({});
  const [baseline, setBaseline] = useState<SettingsValues | null>(null);
  const [pending, setPending] = useState<PendingAction | null>(null);
  const [notice, setNotice] = useState<ActionNotice>(null);
  const [formError, setFormError] = useState<FailureText | null>(null);
  const [violations, setViolations] = useState<WeeekViolation[]>([]);
  const [actionError, setActionError] = useState<string | null>(null);
  const [focusRowKey, setFocusRowKey] = useState<number | null>(null);

  const nextKey = useRef(1);
  const projectRef = useRef<HTMLSelectElement | null>(null);
  const wantProjectFocus = useRef(false);
  const restoreFocus = useRef<HTMLElement | null>(null);

  const saved = useMemo(() => savedValues(binding), [binding]);
  const mode: "create" | "view" | "edit" = !hasBinding ? "create" : editing ? "edit" : "view";
  const locked = canManage && !hasBinding && doc.token_set === false;

  // The effective values: the edit when there is one, else the saved value. A new
  // binding's entry state is `inbox` — unless the board has none: then nothing is
  // chosen, because the server would reject the default (state_not_on_board).
  const form: SettingsValues = useMemo(() => {
    const v = applyEdits(saved, edits);
    if (
      !hasBinding &&
      edits.entryState === undefined &&
      lists.states.status === "ok" &&
      !lists.states.items.some((s) => s.name === DEFAULT_ENTRY_STATE)
    ) {
      return { ...v, entryState: "" };
    }
    return v;
  }, [saved, edits, hasBinding, lists.states.status, lists.states.items]);

  const savedColumnNames = useMemo(() => {
    const names = new Map<number, string>();
    for (const row of binding?.mapping ?? []) if (row.column_name) names.set(row.column_id, row.column_name);
    return names;
  }, [binding]);

  const columnItems = lists.columns.status === "ok" ? lists.columns.items : null;
  const checks = useMemo(
    () => checkRows(form.rows, columnItems, savedColumnNames),
    [form.rows, columnItems, savedColumnNames],
  );
  const canSubmit =
    !rowsInvalid(checks) && form.projectId !== null && form.boardId !== null && form.entryState !== "";
  const dirty = canManage && editing && hasBinding && isDirty(saved, form);
  const changedElsewhere = canManage && editing && hasBinding && baseline !== null && !sameSettings(baseline, saved);
  const boardChanged = hasBinding && mode === "edit" && form.boardId !== saved.boardId && form.rows.length > 0;

  useEffect(() => {
    onDirtyChange?.(dirty);
  }, [dirty, onDirtyChange]);
  useEffect(() => {
    onPendingChange?.(pending !== null);
  }, [pending, onPendingChange]);

  // The baseline of "changed elsewhere": the saved settings the edit started from.
  useEffect(() => {
    if (editing && binding && baseline === null) setBaseline(saved);
    if (!binding && baseline !== null) setBaseline(null);
  }, [editing, binding, baseline, saved]);

  // The creation form reads the native board's states when it opens, and the
  // projects once a token has just been accepted (never on a plain page open).
  const unlocked = canManage && !hasBinding && doc.token_set !== false;
  useEffect(() => {
    if (unlocked) loadStates();
  }, [unlocked, loadStates]);
  const tokenSet = doc.token_set;
  const previousToken = useRef(tokenSet);
  useEffect(() => {
    if (previousToken.current !== true && tokenSet === true && !hasBinding && canManage) loadProjects();
    previousToken.current = tokenSet;
  }, [tokenSet, hasBinding, canManage, loadProjects]);

  // After a request: focus goes back to the control that started it.
  useEffect(() => {
    if (pending !== null || !restoreFocus.current) return;
    const el = restoreFocus.current;
    restoreFocus.current = null;
    if (el.isConnected) el.focus();
  }, [pending]);

  // After entering the form from "Change project or board": focus on the project list.
  useEffect(() => {
    if (wantProjectFocus.current && editing && projectRef.current) {
      projectRef.current.focus();
      wantProjectFocus.current = false;
    }
  });

  const dropViolations = useCallback((match: (field: string) => boolean) => {
    setViolations((vs) => vs.filter((v) => !match(v.field)));
  }, []);

  // ---- entering and leaving the form --------------------------------------------------
  const enterEdit = useCallback(
    (focusProject: boolean) => {
      if (!binding) return;
      setEditing(true);
      setEdits({});
      setBaseline(saved);
      setNotice(null);
      setFormError(null);
      setViolations([]);
      setActionError(null);
      wantProjectFocus.current = focusProject;
      // Every entry reads the lists again: nothing is cached between entries.
      reset();
      loadProjects();
      loadBoards(binding.project_id);
      loadColumns(binding.board_id);
      loadStates();
    },
    [binding, saved, reset, loadProjects, loadBoards, loadColumns, loadStates],
  );

  const leaveEdit = useCallback(() => {
    setEditing(false);
    setEdits({});
    setBaseline(null);
    setFormError(null);
    setViolations([]);
    reset();
  }, [reset]);

  const lastSignal = useRef(addressSignal);
  useEffect(() => {
    if (addressSignal === lastSignal.current) return;
    lastSignal.current = addressSignal;
    if (!binding || !canManage) return;
    if (editing) projectRef.current?.focus();
    else enterEdit(true);
  }, [addressSignal, binding, canManage, editing, enterEdit]);

  // ---- editing the fields -------------------------------------------------------------
  const chooseProject = (id: number | null) => {
    if (id === form.projectId) return;
    const patch: SettingsEdits = { ...edits, projectId: id, boardId: null };
    if (form.boardId !== null) patch.rows = clearColumns(form.rows);
    setEdits(patch);
    clearBoards();
    dropColumns();
    if (id !== null) loadBoards(id);
    dropViolations((f) => f === "project_id" || f === "board_id" || f.startsWith("mapping["));
  };
  const chooseBoard = (id: number | null) => {
    if (id === form.boardId) return;
    // A board change clears the columns of every row; nothing is matched by name.
    setEdits({ ...edits, boardId: id, rows: clearColumns(form.rows) });
    dropColumns();
    if (id !== null) loadColumns(id);
    dropViolations((f) => f === "board_id" || f.startsWith("mapping["));
  };
  const changeRow = (key: number, patch: Partial<Pick<DraftRow, "state" | "columnId">>) => {
    const index = form.rows.findIndex((r) => r.key === key);
    setEdits({ ...edits, rows: form.rows.map((r) => (r.key === key ? { ...r, ...patch } : r)) });
    dropViolations((f) => f.startsWith(`mapping[${index}]`));
  };
  const removeRow = (key: number) => {
    setEdits({ ...edits, rows: form.rows.filter((r) => r.key !== key) });
    // Later rows shift up: every violation by row index is stale.
    dropViolations((f) => f.startsWith("mapping["));
  };
  const addRow = () => {
    const key = nextKey.current++;
    setEdits({ ...edits, rows: [...form.rows, { key, state: "", columnId: null }] });
    setFocusRowKey(key);
  };
  const setEntry = (state: string) => {
    setEdits({ ...edits, entryState: state });
    dropViolations((f) => f === "entry_state");
  };
  const changeInterval = (seconds: number) => {
    setEdits({ ...edits, intervalSeconds: seconds });
    dropViolations((f) => f === "interval_seconds");
  };

  // ---- requests -------------------------------------------------------------------------
  const startRequest = () => {
    restoreFocus.current = document.activeElement instanceof HTMLElement ? document.activeElement : null;
  };

  const boardLabel = (id: number | null): string => {
    const found = lists.boards.items.find((b) => b.id === id);
    if (found) return found.name;
    if (binding && id === binding.board_id) return boardName(binding);
    return t("address.unnamedBoard", { id: id ?? 0 });
  };

  const failedActionText = (failure: WeeekFailure): string | null => {
    const text = failureText(failure);
    if (text?.focusToken) {
      restoreFocus.current = null;
      onFocusToken?.();
    }
    return text?.text ?? null;
  };

  async function save() {
    if (pending !== null || !canSubmit) return;
    startRequest();
    const hadBinding = hasBinding;
    const snapshot = form;
    if (hadBinding && addressChanged(saved, snapshot)) {
      // D2: a changed project or board makes the next pass import a whole board.
      const ok = await confirm({
        title: t("dialog.import.title"),
        message: t("dialog.import.boardChange", { board: boardLabel(snapshot.boardId), entry: snapshot.entryState }),
        confirmLabel: t("dialog.import.confirm"),
      });
      if (!ok) return;
    }
    setPending("save");
    setFormError(null);
    setViolations([]);
    setNotice(null);
    const settings = buildSettings(snapshot);
    const res = hadBinding
      ? await store.operate((key) => replaceWeeekSettings(key, settings))
      : await store.operate((key) => createWeeekBinding(key, settings));
    if (res.ok) {
      setEdits({});
      setEditing(false);
      setBaseline(null);
      reset();
      setNotice(hadBinding ? (res.value.binding?.health === "suspended" ? "savedSuspended" : "saved") : "created");
      setPending(null);
      return;
    }
    const failure = res.failure;
    const text = failureText(failure);
    if (failure.kind === "http" && failure.code === "validation_failed") setViolations(failure.violations);
    if (failure.kind === "http" && (failure.code === "binding_not_found" || failure.code === "binding_exists")) {
      // The form keeps what was typed: it moves to creation or to a change of the existing binding.
      setEdits({
        projectId: snapshot.projectId,
        boardId: snapshot.boardId,
        rows: snapshot.rows,
        entryState: snapshot.entryState,
        intervalSeconds: snapshot.intervalSeconds,
      });
      if (failure.code === "binding_exists") {
        setEditing(true);
        setBaseline(null);
      }
    }
    if (text) setFormError(text);
    if (text?.focusToken) {
      restoreFocus.current = null;
      onFocusToken?.();
    }
    setPending(null);
  }

  async function enable() {
    if (pending !== null || !binding) return;
    startRequest();
    if (!binding.last_pass) {
      // D1: the first pass on this address creates cards.
      const ok = await confirm({
        title: t("dialog.import.title"),
        message: t("dialog.import.firstEnable", { board: boardName(binding), entry: binding.entry_state }),
        confirmLabel: t("dialog.import.enable"),
      });
      if (!ok) return;
    }
    setPending("enable");
    setActionError(null);
    setNotice(null);
    const res = await store.operate((key) => enableWeeekBinding(key));
    if (!res.ok) setActionError(failedActionText(res.failure));
    setPending(null);
  }

  async function disable() {
    if (pending !== null) return;
    startRequest();
    setPending("disable");
    setActionError(null);
    setNotice(null);
    const res = await store.operate((key) => disableWeeekBinding(key));
    if (!res.ok) setActionError(failedActionText(res.failure));
    setPending(null);
  }

  async function unbind() {
    if (pending !== null) return;
    startRequest();
    const ok = await confirm({
      title: t("dialog.unbind.title"),
      message: t("dialog.unbind"),
      confirmLabel: t("dialog.unbind.confirm"),
      confirmVariant: "danger",
    });
    if (!ok) return;
    setPending("unbind");
    setActionError(null);
    setNotice(null);
    const res = await store.operate((key) => deleteWeeekBinding(key), { removesBinding: true });
    if (res.ok) {
      setEditing(false);
      setEdits({});
      setBaseline(null);
      reset();
    } else {
      setActionError(failedActionText(res.failure));
    }
    setPending(null);
  }

  async function cancel() {
    if (pending !== null) return;
    if (dirty) {
      // D5: the common studio confirmation.
      const ok = await confirm({
        title: "Discard unsaved changes?",
        message: "You have unsaved changes that will be lost.",
        confirmLabel: "Discard",
        confirmVariant: "danger",
      });
      if (!ok) return;
    }
    leaveEdit();
  }

  // ---- rendering ------------------------------------------------------------------------
  const places = useMemo(() => placeViolations(violations), [violations]);
  const lines = (list: WeeekViolation[] | undefined) => (list ?? []).map((v) => violationLine(v));
  const rowProblems = useMemo(() => {
    const out = new Map<number, string[]>();
    places.rows.forEach((vs, i) => {
      const row = form.rows[i];
      const params: Record<string, string> = {
        state: row?.state ?? "",
        column: row?.columnId != null ? columnLabel(row.columnId, columnItems, savedColumnNames.get(row.columnId)) : "",
      };
      out.set(
        i,
        vs.map((v) => violationLine(v, params)),
      );
    });
    return out;
  }, [places.rows, form.rows, columnItems, savedColumnNames]);

  if (!hasBinding && !canManage) return null;

  const blockMode: BlockMode = !canManage ? "view" : locked ? "locked" : mode === "view" ? "view" : "edit";
  const saving = pending === "save";
  const viewRows = blockMode === "view" ? saved.rows : form.rows;

  return (
    <>
      {changedElsewhere && (
        <InlineBanner tone="warning" layout="inline">
          {t("state.changedElsewhere")}
        </InlineBanner>
      )}
      {formError && (
        <InlineBanner tone="danger" layout="inline">
          <p>{formError.text}</p>
          {formError.detail && <p className="mt-1">{formError.detail}</p>}
          {places.other.length > 0 && (
            <ul className="mt-1 list-disc pl-4">
              {places.other.map((v, i) => (
                <li key={`${v.field}-${i}`}>{violationLine(v)}</li>
              ))}
            </ul>
          )}
        </InlineBanner>
      )}

      <AddressBlock
        mode={blockMode}
        binding={binding}
        projectId={form.projectId}
        boardId={form.boardId}
        projects={lists.projects}
        boards={lists.boards}
        disabled={saving}
        projectProblems={lines(places.fields.get("project_id"))}
        boardProblems={lines(places.fields.get("board_id"))}
        canLoadProjects={mode === "create"}
        onLoadProjects={loadProjects}
        onRetryProjects={loadProjects}
        onRetryBoards={() => form.projectId !== null && loadBoards(form.projectId)}
        onProject={chooseProject}
        onBoard={chooseBoard}
        onChange={canManage && mode === "view" ? () => enterEdit(true) : undefined}
        projectRef={projectRef}
      />
      <MapBlock
        mode={blockMode}
        binding={binding}
        rows={viewRows}
        checks={checks}
        states={lists.states}
        columns={lists.columns}
        savedColumnNames={savedColumnNames}
        boardChanged={boardChanged}
        disabled={saving}
        rowProblems={rowProblems}
        focusRowKey={focusRowKey}
        onRow={changeRow}
        onRemove={removeRow}
        onAdd={addRow}
        onRetryStates={loadStates}
        onRetryColumns={() => form.boardId !== null && loadColumns(form.boardId)}
        boardChosen={form.boardId !== null}
      />
      <EntryIntervalBlock
        mode={blockMode}
        binding={binding}
        entryState={form.entryState}
        intervalSeconds={form.intervalSeconds}
        states={lists.states}
        disabled={saving}
        entryProblems={(places.fields.get("entry_state") ?? []).map((v) => violationLine(v, { state: form.entryState }))}
        intervalProblems={lines(places.fields.get("interval_seconds"))}
        onEntry={setEntry}
        onInterval={changeInterval}
      />
      {canManage && !locked && (
        <ActionsBlock
          mode={mode}
          binding={binding}
          tokenSet={doc.token_set}
          dirty={dirty}
          canSubmit={canSubmit}
          pending={pending}
          externalBusy={externalBusy}
          notice={notice}
          error={actionError}
          onCreate={() => void save()}
          onSave={() => void save()}
          onEdit={() => enterEdit(false)}
          onCancel={() => void cancel()}
          onEnable={() => void enable()}
          onDisable={() => void disable()}
          onUnbind={() => void unbind()}
        />
      )}
      {dialog}
    </>
  );
}
