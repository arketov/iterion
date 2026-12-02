// The "Project and board" block of the WEEEK sync screen (spec/screens.md,
// "Блок «Проект и доска»"). View mode is a summary "{project} → {board}" by the
// saved names; edit mode is two lists loaded by the operator's actions only.
// A saved project or board that WEEEK no longer lists stays selected and is
// marked "not found in WEEEK": the screen never replaces a choice silently.

import { useId, type RefObject } from "react";

import type { WeeekBinding, WeeekBoard, WeeekProject } from "@/api/weeek";
import { Button } from "@/components/ui/Button";
import { Card } from "@/components/ui/Card";
import { InlineBanner } from "@/components/ui/InlineBanner";
import { Select } from "@/components/ui/Select";
import { Spinner } from "@/components/ui/Spinner";
import { failureText } from "./errorText";
import { t } from "./texts";
import type { ListState } from "./useSettingsLists";

export type BlockMode = "view" | "edit" | "locked";

export interface AddressBlockProps {
  mode: BlockMode;
  /** The saved binding (names for the summary and for "not found" marks). */
  binding: WeeekBinding | null;
  projectId: number | null;
  boardId: number | null;
  projects: ListState<WeeekProject>;
  boards: ListState<WeeekBoard>;
  /** The form is locked while a save runs. */
  disabled: boolean;
  /** Violations of the server at the two fields. */
  projectProblems: string[];
  boardProblems: string[];
  /** "Load projects" is offered (a token is saved, nothing loaded yet). */
  canLoadProjects: boolean;
  onLoadProjects: () => void;
  onRetryProjects: () => void;
  onRetryBoards: () => void;
  onProject: (id: number | null) => void;
  onBoard: (id: number | null) => void;
  /** "Change project or board" of the summary (a manager only). */
  onChange?: () => void;
  projectRef?: RefObject<HTMLSelectElement | null>;
}

export function projectName(binding: WeeekBinding): string {
  return binding.project_name || t("address.unnamedProject", { id: binding.project_id });
}
export function boardName(binding: WeeekBinding): string {
  return binding.board_name || t("address.unnamedBoard", { id: binding.board_id });
}

function parseId(value: string): number | null {
  return value === "" ? null : Number(value);
}

export function AddressBlock(props: AddressBlockProps) {
  const ids = useId();
  const { mode, binding } = props;
  const heading = (
    <h2 id={`${ids}-heading`} className="text-sm font-semibold text-fg-default">
      {t("address.heading")}
    </h2>
  );

  if (mode === "locked") {
    return (
      <Card role="region" aria-labelledby={`${ids}-heading`} className="space-y-2 text-label">
        {heading}
        <p className="text-micro text-fg-muted">{t("address.needsToken")}</p>
      </Card>
    );
  }

  if (mode === "view") {
    return (
      <Card role="region" aria-labelledby={`${ids}-heading`} className="space-y-2 text-label">
        {heading}
        {binding && (
          <p className="font-medium" data-testid="weeek-address-summary">
            {projectName(binding)} → {boardName(binding)}
          </p>
        )}
        {props.onChange && (
          <Button size="md" variant="secondary" onClick={props.onChange}>
            {t("address.change")}
          </Button>
        )}
      </Card>
    );
  }

  // ---- edit ---------------------------------------------------------------------
  const { projects, boards, projectId, boardId } = props;
  const savedProjectId = binding?.project_id ?? null;
  const savedBoardId = binding?.board_id ?? null;

  const projectMissing =
    projectId !== null && projects.status === "ok" && !projects.items.some((p) => p.id === projectId);
  const boardMissing =
    boardId !== null &&
    boards.status === "ok" &&
    boards.forId === projectId &&
    !boards.items.some((b) => b.id === boardId);

  // A saved choice stays in the list while the list loads or when it is gone.
  const projectKeep =
    projectId !== null && !projects.items.some((p) => p.id === projectId)
      ? savedProjectId === projectId
        ? (binding?.project_name || t("address.unnamedProject", { id: projectId }))
        : t("address.unnamedProject", { id: projectId })
      : null;
  const boardKeep =
    boardId !== null && !boards.items.some((b) => b.id === boardId)
      ? savedBoardId === boardId
        ? (binding?.board_name || t("address.unnamedBoard", { id: boardId }))
        : t("address.unnamedBoard", { id: boardId })
      : null;

  const projectProblem = props.projectProblems.length > 0;
  const boardProblem = props.boardProblems.length > 0;
  const noProjectChosen = projectId === null;
  const loadError = (list: ListState<unknown>) => {
    const text = list.failure ? failureText(list.failure) : null;
    return text?.text ?? null;
  };

  return (
    <Card role="region" aria-labelledby={`${ids}-heading`} className="space-y-3 text-label">
      {heading}

      <div className="grid gap-3 sm:grid-cols-2">
        <div className="space-y-1">
          <label htmlFor={`${ids}-project`} className="block text-micro font-medium text-fg-default">
            {t("address.project")}
          </label>
          <Select
            id={`${ids}-project`}
            ref={props.projectRef}
            size="md"
            value={projectId === null ? "" : String(projectId)}
            disabled={props.disabled || projects.status === "error"}
            error={projectProblem || projectMissing}
            aria-busy={projects.status === "loading" || undefined}
            aria-describedby={describedBy(ids, "project", projectProblem, projectMissing)}
            onChange={(e) => props.onProject(parseId(e.target.value))}
          >
            <option value="">{t("address.choose")}</option>
            {projectKeep !== null && (
              <option value={String(projectId)}>
                {projectMissing ? `${projectKeep} (${t("address.notFound")})` : projectKeep}
              </option>
            )}
            {projects.items.map((p) => (
              <option key={p.id} value={String(p.id)}>
                {p.name}
              </option>
            ))}
          </Select>
          <ListNotes
            loading={projects.status === "loading"}
            empty={projects.status === "ok" && projects.items.length === 0}
            emptyText={t("address.projectsEmpty")}
            error={projects.status === "error"}
            errorDetail={loadError(projects)}
            onRetry={props.onRetryProjects}
            disabled={props.disabled}
          />
          {props.canLoadProjects && projects.status === "idle" && (
            <Button size="md" variant="secondary" onClick={props.onLoadProjects} disabled={props.disabled}>
              {t("action.loadProjects")}
            </Button>
          )}
          {projectMissing && (
            <p id={`${ids}-project-missing`} className="text-micro text-warning-fg">
              {t("address.notFound")}
            </p>
          )}
          {projectProblem && (
            <p id={`${ids}-project-problem`} className="text-micro text-danger-fg">
              {props.projectProblems.join(" ")}
            </p>
          )}
        </div>

        <div className="space-y-1">
          <label htmlFor={`${ids}-board`} className="block text-micro font-medium text-fg-default">
            {t("address.board")}
          </label>
          <Select
            id={`${ids}-board`}
            size="md"
            value={boardId === null ? "" : String(boardId)}
            disabled={props.disabled || noProjectChosen || boards.status === "error"}
            error={boardProblem || boardMissing}
            aria-busy={boards.status === "loading" || undefined}
            aria-describedby={describedBy(ids, "board", boardProblem, boardMissing)}
            onChange={(e) => props.onBoard(parseId(e.target.value))}
          >
            <option value="">{t("address.choose")}</option>
            {boardKeep !== null && (
              <option value={String(boardId)}>
                {boardMissing ? `${boardKeep} (${t("address.notFound")})` : boardKeep}
              </option>
            )}
            {boards.items.map((b) => (
              <option key={b.id} value={String(b.id)}>
                {b.is_private ? `${b.name} (${t("address.private")})` : b.name}
              </option>
            ))}
          </Select>
          <ListNotes
            loading={boards.status === "loading"}
            empty={boards.status === "ok" && boards.items.length === 0}
            emptyText={t("address.boardsEmpty")}
            error={boards.status === "error"}
            errorDetail={loadError(boards)}
            onRetry={props.onRetryBoards}
            disabled={props.disabled}
          />
          {boardMissing && (
            <p id={`${ids}-board-missing`} className="text-micro text-warning-fg">
              {t("address.notFound")}
            </p>
          )}
          {boardProblem && (
            <p id={`${ids}-board-problem`} className="text-micro text-danger-fg">
              {props.boardProblems.join(" ")}
            </p>
          )}
        </div>
      </div>
    </Card>
  );
}

function describedBy(ids: string, field: string, problem: boolean, missing: boolean): string | undefined {
  const parts = [];
  if (missing) parts.push(`${ids}-${field}-missing`);
  if (problem) parts.push(`${ids}-${field}-problem`);
  return parts.length > 0 ? parts.join(" ") : undefined;
}

/** Loading, empty and error notes of one list, with its own "Retry". */
function ListNotes(props: {
  loading: boolean;
  empty: boolean;
  emptyText: string;
  error: boolean;
  errorDetail: string | null;
  onRetry: () => void;
  disabled: boolean;
}) {
  return (
    <>
      {props.loading && (
        <p className="flex items-center gap-2 text-micro text-fg-muted">
          <Spinner size="xs" /> <span className="sr-only">…</span>
        </p>
      )}
      {props.empty && <p className="text-micro text-fg-muted">{props.emptyText}</p>}
      {props.error && (
        <InlineBanner
          tone="danger"
          layout="inline"
          action={
            <Button size="sm" variant="secondary" onClick={props.onRetry} disabled={props.disabled}>
              {t("action.retry")}
            </Button>
          }
        >
          <p>{t("address.listError")}</p>
          {props.errorDetail && <p className="mt-1">{props.errorDetail}</p>}
        </InlineBanner>
      )}
    </>
  );
}
