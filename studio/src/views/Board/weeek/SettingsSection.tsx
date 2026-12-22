// The settings of the WEEEK sync screen — the blocks "Connection", "Import",
// "Statuses", "Tags ↔ labels", "Comments" and "Actions" — and the layer of
// edits that holds what the operator typed over the saved settings
// (spec/screens.md, "Раскладка экрана", "Диалоги подтверждения", "Ошибки и
// нарушения"). The five blocks are ONE form and one replace of the settings.
//
// What this component owns:
//   - the mode: a summary (a binding exists), the form over a binding
//     ("Edit settings"), the creation form (no binding), locked (no token);
//   - the edits: a field is the operator's edit when there is one, else the
//     saved value, so a poll never erases or blinks what was typed; edits live
//     in memory only and are dropped when the page or the team changes;
//   - the warning when the saved settings changed elsewhere meanwhile;
//   - the confirmations D1 (first enable), D2 (project change), D3 (widening),
//     D4 (comments to WEEEK), D5 (unbind), D7 (discard); D6 (delete the token)
//     belongs to the token block;
//   - the requests R6–R10 through the shared store, one at a time, and where
//     each failure is shown (above the form, at the field or row, in "Actions").
// The lists (R3, R5, R11, R12, the native board's states and labels) come from
// `useSettingsLists`.

import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from "react";

import {
  createWeeekBinding,
  deleteWeeekBinding,
  disableWeeekBinding,
  enableWeeekBinding,
  replaceWeeekSettings,
  type WeeekFailure,
  type WeeekStateDocument,
} from "@/api/weeek";
import { InlineBanner } from "@/components/ui/InlineBanner";
import { useConfirm } from "@/hooks/useConfirm";
import { ActionsBlock, type ActionNotice, type PendingAction } from "./ActionsBlock";
import type { BlockMode, BlockProps } from "./blockParts";
import { CommentsBlock } from "./CommentsBlock";
import { ConnectionBlock, PROJECT_CONTROL_ID } from "./ConnectionBlock";
import { enableQuestion, saveQuestion } from "./dialogs";
import { failureText, type FailureText } from "./errorText";
import { ImportBlock } from "./ImportBlock";
import {
  applyEdits,
  buildSettings,
  hasClientErrors,
  isDirty,
  isGone,
  placeViolations,
  sameSettings,
  savedValues,
  sentRows,
  violationLine,
  type PlacedViolation,
  type SettingsEdits,
  type SettingsValues,
  type ViolationPlace,
} from "./settingsModel";
import { StatusesBlock } from "./StatusesBlock";
import type { WeeekStatusStore } from "./statusStore";
import { TagsBlock } from "./TagsBlock";
import { t } from "./texts";
import { useSettingsLists } from "./useSettingsLists";

export interface SettingsSectionProps {
  doc: WeeekStateDocument;
  /** The binding key: the team id, or "local". */
  teamKey: string;
  canManage: boolean;
  store: WeeekStatusStore;
  /** The token block: it is part of the "Connection" block. */
  token?: ReactNode;
  /** Raise the counter to enter the form with focus on the project list ("Change project"). */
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

export function SettingsSection({
  doc,
  teamKey,
  canManage,
  store,
  token = null,
  addressSignal = 0,
  externalBusy = false,
  onDirtyChange,
  onPendingChange,
  onFocusToken,
}: SettingsSectionProps) {
  const binding = doc.binding;
  const hasBinding = binding !== null;
  const lists = useSettingsLists(teamKey);
  const { loadProjects, loadColumns, loadMembers, loadTags, loadStates, loadLabels, reset } = lists;
  const { confirm, dialog } = useConfirm();

  const [editing, setEditing] = useState(false);
  const [edits, setEdits] = useState<SettingsEdits>({});
  const [baseline, setBaseline] = useState<SettingsValues | null>(null);
  const [pending, setPending] = useState<PendingAction | null>(null);
  const [notice, setNotice] = useState<ActionNotice>(null);
  const [formError, setFormError] = useState<FailureText | null>(null);
  const [violations, setViolations] = useState<PlacedViolation[]>([]);
  const [actionError, setActionError] = useState<string | null>(null);

  const focusTarget = useRef<string | null>(null);
  const restoreFocus = useRef<HTMLElement | null>(null);

  const saved = useMemo(() => savedValues(binding), [binding]);
  const mode: "create" | "view" | "edit" = !hasBinding ? "create" : editing ? "edit" : "view";
  const locked = canManage && !hasBinding && doc.token_set === false;

  // A new binding's filter holds the token's owner until the operator touches it.
  const membersUntouched = !hasBinding && edits.members === undefined;
  const form: SettingsValues = useMemo(() => {
    const v = applyEdits(saved, edits);
    if (!membersUntouched || lists.members.status !== "ok") return v;
    const owner = lists.members.items.find((m) => m.owner);
    return { ...v, members: owner ? [{ id: owner.id, name: owner.name }] : [] };
  }, [saved, edits, membersUntouched, lists.members.status, lists.members.items]);

  const ownerPending = canManage && membersUntouched && lists.members.status !== "ok";
  const ownerMissing =
    canManage && !hasBinding && lists.members.status === "ok" && !lists.members.items.some((m) => m.owner);

  const canSubmit = form.projectId !== null && !hasClientErrors(form);
  const dirty = canManage && editing && hasBinding && isDirty(saved, form);
  const changedElsewhere = canManage && editing && hasBinding && baseline !== null && !sameSettings(baseline, saved);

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

  // The creation form reads the native board when it opens; WEEEK is read once a
  // token has just been accepted, or on "Load projects" (never on a plain open).
  const unlocked = canManage && !hasBinding && doc.token_set !== false;
  useEffect(() => {
    if (!unlocked) return;
    loadStates();
    loadLabels();
  }, [unlocked, loadStates, loadLabels]);
  const loadWeeekLists = useCallback(() => {
    loadProjects();
    loadMembers();
    loadTags();
  }, [loadProjects, loadMembers, loadTags]);
  const tokenSet = doc.token_set;
  const previousToken = useRef(tokenSet);
  useEffect(() => {
    if (previousToken.current !== true && tokenSet === true && !hasBinding && canManage) loadWeeekLists();
    previousToken.current = tokenSet;
  }, [tokenSet, hasBinding, canManage, loadWeeekLists]);

  // After a request: focus goes back to the control that started it.
  useEffect(() => {
    if (pending !== null || !restoreFocus.current) return;
    const el = restoreFocus.current;
    restoreFocus.current = null;
    if (el.isConnected) el.focus();
  }, [pending]);

  // Focus asked for an element the next render brings (a new row, a moved row, the project list).
  useEffect(() => {
    if (focusTarget.current === null) return;
    const el = document.getElementById(focusTarget.current);
    if (!el) return;
    focusTarget.current = null;
    el.focus();
  });
  const focus = useCallback((elementId: string) => {
    focusTarget.current = elementId;
  }, []);

  const dropViolations = useCallback((touched: (place: ViolationPlace) => boolean) => {
    setViolations((vs) => vs.filter((p) => !touched(p.place)));
  }, []);
  const change = useCallback(
    (patch: SettingsEdits, touched?: (place: ViolationPlace) => boolean) => {
      setEdits((prev) => ({ ...prev, ...patch }));
      if (touched) dropViolations(touched);
    },
    [dropViolations],
  );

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
      if (focusProject) focus(PROJECT_CONTROL_ID);
      // Every entry reads the lists again: nothing is cached between entries.
      reset();
      loadWeeekLists();
      loadColumns(binding.project_id);
      loadStates();
      loadLabels();
    },
    [binding, saved, focus, reset, loadWeeekLists, loadColumns, loadStates, loadLabels],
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
    if (editing) document.getElementById(PROJECT_CONTROL_ID)?.focus();
    else enterEdit(true);
  }, [addressSignal, binding, canManage, editing, enterEdit]);

  // A change of the project reads its column names; the rows keep their names.
  const chooseProject = (id: number) => {
    if (id === form.projectId) return;
    change({ projectId: id }, (p) => p.at === "field" && p.field === "project_id");
    loadColumns(id);
  };

  // ---- requests -------------------------------------------------------------------------
  const startRequest = () => {
    restoreFocus.current = document.activeElement instanceof HTMLElement ? document.activeElement : null;
  };

  const projectName = (id: number | null): string =>
    lists.projects.items.find((p) => p.id === id)?.name ||
    (binding && id === binding.project_id && binding.project_name) ||
    t("address.unnamedProject", { id: id ?? 0 });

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
    // A creation whose members the operator left alone sends them only when the
    // token's owner was found: otherwise the server puts the owner in itself.
    const includeMembers = !membersUntouched || lists.members.items.some((m) => m.owner);
    const question = saveQuestion(hadBinding ? saved : null, snapshot, projectName(snapshot.projectId));
    if (question && !(await confirm(question))) return;
    setPending("save");
    setFormError(null);
    setViolations([]);
    setNotice(null);
    const settings = buildSettings(snapshot, includeMembers);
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
    if (failure.kind === "http" && failure.code === "validation_failed") {
      setViolations(placeViolations(failure.violations, sentRows(snapshot)));
    }
    if (failure.kind === "http" && (failure.code === "binding_not_found" || failure.code === "binding_exists")) {
      // The form keeps what was typed: it moves to creation or to a change of the existing binding.
      const kept: SettingsEdits = { ...snapshot };
      if (!includeMembers) delete kept.members;
      setEdits(kept);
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
    // D1: only the first pass of the binding asks.
    if (!binding.last_pass && !(await confirm(enableQuestion(binding)))) return;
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
      // D7: the common studio confirmation.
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
  if (!hasBinding && !canManage) return null;

  const blockMode: BlockMode = !canManage ? "view" : locked ? "locked" : mode === "view" ? "view" : "edit";
  const block: BlockProps = {
    mode: blockMode,
    values: blockMode === "view" ? saved : form,
    saved,
    binding,
    lists,
    violations: blockMode === "edit" ? violations : [],
    disabled: pending === "save",
    change,
    focus,
  };
  // A violation whose row or member left the form is listed above it, as sent.
  const orphans = violations.filter((p) => p.place.at === "other" || isGone(p.place, form));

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
          {orphans.length > 0 && (
            <ul className="mt-1 list-disc pl-4">
              {orphans.map((p, i) => (
                <li key={`${p.v.field}-${i}`}>
                  {p.place.at === "other" ? violationLine(p, form) : p.v.message}
                </li>
              ))}
            </ul>
          )}
        </InlineBanner>
      )}

      <ConnectionBlock
        {...block}
        token={token}
        canLoadProjects={mode === "create" && doc.token_set !== false}
        onLoadProjects={loadWeeekLists}
        onRetryProjects={loadProjects}
        onProject={chooseProject}
        onChange={canManage && mode === "view" ? () => enterEdit(true) : undefined}
      />
      <ImportBlock {...block} ownerPending={ownerPending} ownerMissing={ownerMissing} />
      <StatusesBlock {...block} />
      <TagsBlock {...block} />
      <CommentsBlock {...block} />
      {canManage && !locked && (
        <ActionsBlock
          mode={mode}
          binding={binding}
          tokenSet={doc.token_set}
          dirty={dirty}
          canSubmit={canSubmit}
          needsProject={form.projectId === null}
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
