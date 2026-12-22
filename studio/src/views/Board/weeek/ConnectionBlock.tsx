// The "Connection" block of the WEEEK sync screen (spec/screens.md, "Блок
// «Подключение»"): the token, the project and the interval. There is no board
// to choose: the sync works with every board of the project. A saved project
// WEEEK no longer lists stays selected and is marked "not found in WEEEK": the
// screen never replaces a choice silently.

import { useId, type ReactNode } from "react";

import { Button } from "@/components/ui/Button";
import { Select } from "@/components/ui/Select";
import { BlockCard, describedBy, linesAt, ListNote, type BlockProps } from "./blockParts";
import { SearchPicker } from "./SearchPicker";
import { intervalOptions } from "./settingsModel";
import { t } from "./texts";

export const PROJECT_CONTROL_ID = "weeek-project";

export interface ConnectionBlockProps extends BlockProps {
  /** The token block (it sits first in this one, in every mode). */
  token: ReactNode;
  /** "Load projects" is offered (a creation form, nothing loaded yet). */
  canLoadProjects: boolean;
  onLoadProjects: () => void;
  /** "Retry" of a failed project list: reads that list only. */
  onRetryProjects: () => void;
  onProject: (id: number) => void;
  /** "Change project" of the summary (a manager only). */
  onChange?: () => void;
}

export function ConnectionBlock(props: ConnectionBlockProps) {
  const ids = useId();
  const { mode, binding, values, lists } = props;
  const projects = lists.projects;

  const projectName = (id: number): string => {
    const listed = projects.items.find((p) => p.id === id);
    if (listed) return listed.name;
    if (binding && binding.project_id === id && binding.project_name) return binding.project_name;
    return t("address.unnamedProject", { id });
  };

  const projectLines = linesAt(props.violations, values, (p) => p.at === "field" && p.field === "project_id");
  const intervalLines = linesAt(props.violations, values, (p) => p.at === "field" && p.field === "interval_seconds");

  const options = intervalOptions(values.intervalSeconds);

  let body: ReactNode;
  if (mode === "locked") {
    body = (
      <div className="space-y-1">
        <p className="text-micro font-medium text-fg-default">{t("conn.project")}</p>
        <p className="text-micro text-fg-muted">{t("address.needsToken")}</p>
      </div>
    );
  } else if (mode === "view") {
    body = (
      <>
        {binding && (
          <dl className="grid gap-x-4 gap-y-1 sm:grid-cols-2">
            <div>
              <dt className="text-micro text-fg-muted">{t("conn.project")}</dt>
              <dd className="font-medium" data-testid="weeek-project-summary">
                {projectName(binding.project_id)}
              </dd>
            </div>
            <div>
              <dt className="text-micro text-fg-muted">{t("interval.label")}</dt>
              <dd className="font-medium">
                {options.find((o) => o.seconds === values.intervalSeconds)?.label ?? ""}
              </dd>
            </div>
          </dl>
        )}
        <p className="text-micro text-fg-muted">{t("conn.hint")}</p>
        {props.onChange && (
          <Button size="md" variant="secondary" onClick={props.onChange}>
            {t("conn.change")}
          </Button>
        )}
      </>
    );
  } else {
    const chosen = values.projectId;
    const missing = chosen !== null && projects.status === "ok" && !projects.items.some((p) => p.id === chosen);
    const problem = projectLines.length > 0;
    const intervalProblem = intervalLines.length > 0;
    body = (
      <div className="grid gap-3 sm:grid-cols-2">
        <div className="space-y-1">
          <label id={`${ids}-project-label`} htmlFor={PROJECT_CONTROL_ID} className="block text-micro font-medium text-fg-default">
            {t("conn.project")}
          </label>
          <SearchPicker
            id={PROJECT_CONTROL_ID}
            labelledBy={`${ids}-project-label`}
            describedBy={describedBy(
              `${ids}-project-hint`,
              missing && `${ids}-project-missing`,
              problem && `${ids}-project-problem`,
            )}
            invalid={problem || missing}
            disabled={props.disabled || projects.status === "error"}
            busy={projects.status === "loading"}
            text={chosen === null ? t("address.choose") : projectName(chosen)}
            empty={chosen === null}
            options={projects.items.map((p) => ({ id: String(p.id), label: p.name }))}
            selectedId={chosen === null ? null : String(chosen)}
            status={projects.status === "loading" ? t("list.loading") : null}
            onPick={(id) => props.onProject(Number(id))}
          />
          <ListNote
            list={projects}
            emptyText={t("address.projectsEmpty")}
            onRetry={props.onRetryProjects}
            disabled={props.disabled}
          />
          {props.canLoadProjects && projects.status === "idle" && (
            <Button size="md" variant="secondary" onClick={props.onLoadProjects} disabled={props.disabled}>
              {t("action.loadProjects")}
            </Button>
          )}
          {missing && (
            <p id={`${ids}-project-missing`} className="text-micro text-warning-fg">
              {t("address.notFound")}
            </p>
          )}
          {problem && (
            <p id={`${ids}-project-problem`} className="text-micro text-danger-fg">
              {projectLines.join(" ")}
            </p>
          )}
          <p id={`${ids}-project-hint`} className="text-micro text-fg-muted">
            {t("conn.hint")}
          </p>
        </div>

        <div className="space-y-1">
          <label htmlFor={`${ids}-interval`} className="block text-micro font-medium text-fg-default">
            {t("interval.label")}
          </label>
          <Select
            id={`${ids}-interval`}
            size="md"
            value={String(values.intervalSeconds)}
            disabled={props.disabled}
            error={intervalProblem}
            aria-describedby={describedBy(`${ids}-interval-hint`, intervalProblem && `${ids}-interval-problem`)}
            onChange={(e) =>
              props.change(
                { intervalSeconds: Number(e.target.value) },
                (p) => p.at === "field" && p.field === "interval_seconds",
              )
            }
          >
            {options.map((o) => (
              <option key={o.seconds} value={String(o.seconds)}>
                {o.label}
              </option>
            ))}
          </Select>
          <p id={`${ids}-interval-hint`} className="text-micro text-fg-muted">
            {t("interval.hint")}
          </p>
          {intervalProblem && (
            <p id={`${ids}-interval-problem`} className="text-micro text-danger-fg">
              {intervalLines.join(" ")}
            </p>
          )}
        </div>
      </div>
    );
  }

  return (
    <BlockCard title={t("conn.heading")} problems={mode === "edit" ? projectLines.length + intervalLines.length : 0}>
      {props.token}
      {body}
    </BlockCard>
  );
}
