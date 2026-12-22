// The "Actions" block of the WEEEK sync screen (spec/screens.md, "Блок
// «Действия»"): the buttons by mode and the reasons a button is unavailable.
// One request of the page at a time: while any runs, every button of the block
// is blocked and the one that was pressed shows progress. "Resume sync" lives in
// the suspension banner of the status block; it is blocked by the same rule.

import { useId } from "react";

import type { WeeekBinding } from "@/api/weeek";
import { Button } from "@/components/ui/Button";
import { Card } from "@/components/ui/Card";
import { InlineBanner } from "@/components/ui/InlineBanner";
import { t } from "./texts";

export type PendingAction = "save" | "enable" | "disable" | "unbind";
export type ActionsMode = "create" | "view" | "edit";
export type ActionNotice = "created" | "saved" | "savedSuspended" | null;

export interface ActionsBlockProps {
  mode: ActionsMode;
  binding: WeeekBinding | null;
  tokenSet: boolean | null;
  /** Unsaved edits are in the form. */
  dirty: boolean;
  /** Nothing in the form blocks a save (no client violations, the project chosen). */
  canSubmit: boolean;
  /** No project is chosen yet: "Create binding" says so. */
  needsProject: boolean;
  pending: PendingAction | null;
  /** Another request of the page runs (the banner's "Resume sync"). */
  externalBusy: boolean;
  notice: ActionNotice;
  /** The text of a failed R8–R10, shown in this block. */
  error: string | null;
  onCreate: () => void;
  onSave: () => void;
  onEdit: () => void;
  onCancel: () => void;
  onEnable: () => void;
  onDisable: () => void;
  onUnbind: () => void;
}

export function ActionsBlock(props: ActionsBlockProps) {
  const ids = useId();
  const { mode, binding, pending } = props;
  const busy = pending !== null || props.externalBusy;
  const off = binding?.health === "disabled";
  const needsSave = mode === "edit" && props.dirty;
  const needsToken = props.tokenSet === false;
  const hintSave = `${ids}-needs-save`;
  const hintToken = `${ids}-needs-token`;
  const hintProject = `${ids}-needs-project`;
  const noProject = mode === "create" && props.needsProject;

  const enableBlocked = busy || needsSave || needsToken;
  const enableDescribed = [needsSave ? hintSave : null, needsToken ? hintToken : null]
    .filter((x): x is string => x !== null)
    .join(" ");

  return (
    <Card role="region" aria-labelledby={`${ids}-heading`} className="space-y-3 text-label">
      <h2 id={`${ids}-heading`} className="sr-only">
        {t("action.heading")}
      </h2>

      {props.notice === "created" && (
        <InlineBanner tone="success" layout="inline">
          {t("created.next")}
        </InlineBanner>
      )}
      {props.notice === "saved" && (
        <InlineBanner tone="success" layout="inline">
          {t("saved")}
        </InlineBanner>
      )}
      {props.notice === "savedSuspended" && (
        <InlineBanner tone="warning" layout="inline">
          {t("saved.stillSuspended")}
        </InlineBanner>
      )}
      {props.error && (
        <InlineBanner tone="danger" layout="inline">
          {props.error}
        </InlineBanner>
      )}

      <div className="flex flex-wrap items-center gap-2">
        {mode === "create" && (
          <Button
            variant="primary"
            size="md"
            loading={pending === "save"}
            disabled={busy || !props.canSubmit}
            aria-describedby={noProject ? hintProject : undefined}
            onClick={props.onCreate}
          >
            {t("action.create")}
          </Button>
        )}

        {mode === "edit" && (
          <Button
            variant="primary"
            size="md"
            loading={pending === "save"}
            disabled={busy || !props.dirty || !props.canSubmit}
            onClick={props.onSave}
          >
            {t("action.save")}
          </Button>
        )}

        {mode === "view" && binding && off && (
          <Button
            variant="primary"
            size="md"
            loading={pending === "enable"}
            disabled={enableBlocked}
            aria-describedby={enableDescribed || undefined}
            onClick={props.onEnable}
          >
            {t("action.enable")}
          </Button>
        )}
        {mode === "view" && binding && (
          <Button variant="secondary" size="md" disabled={busy} onClick={props.onEdit}>
            {t("action.edit")}
          </Button>
        )}
        {mode === "edit" && (
          <Button variant="secondary" size="md" disabled={busy} onClick={props.onCancel}>
            {t("action.cancel")}
          </Button>
        )}

        {mode === "edit" && binding && off && (
          <Button
            variant="secondary"
            size="md"
            loading={pending === "enable"}
            disabled={enableBlocked}
            aria-describedby={enableDescribed || undefined}
            onClick={props.onEnable}
          >
            {t("action.enable")}
          </Button>
        )}
        {mode !== "create" && binding && !off && (
          <Button
            variant="secondary"
            size="md"
            loading={pending === "disable"}
            disabled={busy || needsSave}
            aria-describedby={needsSave ? hintSave : undefined}
            onClick={props.onDisable}
          >
            {t("action.disable")}
          </Button>
        )}

        {mode !== "create" && binding && (
          <span className="ml-auto">
            <Button
              variant="ghost"
              size="md"
              loading={pending === "unbind"}
              disabled={busy}
              onClick={props.onUnbind}
            >
              {t("action.unbind")}
            </Button>
          </span>
        )}
      </div>

      {noProject && (
        <p id={hintProject} className="text-micro text-fg-muted">
          {t("block.needsProject")}
        </p>
      )}
      {needsSave && (
        <p id={hintSave} className="text-micro text-fg-muted">
          {t("action.enableNeedsSave")}
        </p>
      )}
      {needsToken && mode !== "create" && off && (
        <p id={hintToken} className="text-micro text-fg-muted">
          {t("action.enableNeedsToken")}
        </p>
      )}
    </Card>
  );
}
