// The "Entry state and interval" block of the WEEEK sync screen (spec/screens.md,
// "Блок «Входное состояние и интервал»"). The entry state is a list of the
// native board's states (default `inbox`; when the board has none, nothing is
// chosen and the field is required — the screen never substitutes another
// state silently). The interval is a fixed set whose floor is 1 minute; a saved
// value outside the set is the first option and stays selected.

import { useId } from "react";

import type { WeeekBinding } from "@/api/weeek";
import type { NativeState } from "@/api/native";
import { Card } from "@/components/ui/Card";
import { Select } from "@/components/ui/Select";
import type { BlockMode } from "./AddressBlock";
import { intervalOptions, stateLabel } from "./settingsModel";
import { t } from "./texts";
import type { ListState } from "./useSettingsLists";

export interface EntryIntervalBlockProps {
  mode: BlockMode;
  binding: WeeekBinding | null;
  entryState: string;
  intervalSeconds: number;
  states: ListState<NativeState>;
  disabled: boolean;
  entryProblems: string[];
  intervalProblems: string[];
  onEntry: (state: string) => void;
  onInterval: (seconds: number) => void;
}

export function EntryIntervalBlock(props: EntryIntervalBlockProps) {
  const ids = useId();
  const { mode, states } = props;
  const heading = (
    <h2 id={`${ids}-heading`} className="text-sm font-semibold text-fg-default">
      {t("entry.heading")}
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

  const options = intervalOptions(props.intervalSeconds);
  const currentInterval = options.find((o) => o.seconds === props.intervalSeconds);
  const entryDegraded = props.binding?.degraded?.entry !== undefined;
  const chosen = states.items.find((s) => s.name === props.entryState);

  if (mode === "view") {
    return (
      <Card role="region" aria-labelledby={`${ids}-heading`} className="space-y-2 text-label">
        {heading}
        <dl className="space-y-1">
          <div>
            <dt className="text-micro text-fg-muted">{t("entry.label")}</dt>
            <dd className="font-medium">
              <span className="font-mono">{props.entryState}</span>
              {entryDegraded && <span className="ml-2 text-micro text-warning-fg">{t("entry.missing")}</span>}
            </dd>
          </div>
          <div>
            <dt className="text-micro text-fg-muted">{t("interval.label")}</dt>
            <dd className="font-medium">{currentInterval?.label ?? ""}</dd>
          </div>
        </dl>
      </Card>
    );
  }

  // ---- edit ---------------------------------------------------------------------
  const statesOk = states.status === "ok";
  const entryUnknown = props.entryState !== "" && statesOk && chosen === undefined;
  const entryProblem = props.entryProblems.length > 0;
  const intervalProblem = props.intervalProblems.length > 0;
  const entryDescribed = [
    `${ids}-entry-hint`,
    chosen?.terminal ? `${ids}-entry-terminal` : null,
    entryUnknown ? `${ids}-entry-missing` : null,
    entryProblem ? `${ids}-entry-problem` : null,
  ]
    .filter((x): x is string => x !== null)
    .join(" ");
  const intervalDescribed = [`${ids}-interval-hint`, intervalProblem ? `${ids}-interval-problem` : null]
    .filter((x): x is string => x !== null)
    .join(" ");

  return (
    <Card role="region" aria-labelledby={`${ids}-heading`} className="space-y-3 text-label">
      {heading}
      <div className="grid gap-3 sm:grid-cols-2">
        <div className="space-y-1">
          <label htmlFor={`${ids}-entry`} className="block text-micro font-medium text-fg-default">
            {t("entry.label")}
          </label>
          <Select
            id={`${ids}-entry`}
            size="md"
            value={props.entryState}
            disabled={props.disabled || !statesOk}
            error={entryProblem || entryUnknown || props.entryState === ""}
            aria-required="true"
            aria-describedby={entryDescribed}
            onChange={(e) => props.onEntry(e.target.value)}
          >
            <option value="">{t("address.choose")}</option>
            {entryUnknown && <option value={props.entryState}>{`${props.entryState} (${t("entry.missing")})`}</option>}
            {!statesOk && props.entryState !== "" && <option value={props.entryState}>{props.entryState}</option>}
            {states.items.map((s) => (
              <option key={s.name} value={s.name}>
                {stateLabel(s)}
              </option>
            ))}
          </Select>
          <p id={`${ids}-entry-hint`} className="text-micro text-fg-muted">
            {t("entry.hint")}
          </p>
          {chosen?.terminal && (
            <p id={`${ids}-entry-terminal`} className="text-micro text-warning-fg">
              {t("entry.terminal", { state: chosen.name })}
            </p>
          )}
          {entryUnknown && (
            <p id={`${ids}-entry-missing`} className="text-micro text-warning-fg">
              {t("entry.missing")}
            </p>
          )}
          {entryProblem && (
            <p id={`${ids}-entry-problem`} className="text-micro text-danger-fg">
              {props.entryProblems.join(" ")}
            </p>
          )}
        </div>

        <div className="space-y-1">
          <label htmlFor={`${ids}-interval`} className="block text-micro font-medium text-fg-default">
            {t("interval.label")}
          </label>
          <Select
            id={`${ids}-interval`}
            size="md"
            value={String(props.intervalSeconds)}
            disabled={props.disabled}
            error={intervalProblem}
            aria-describedby={intervalDescribed}
            onChange={(e) => props.onInterval(Number(e.target.value))}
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
              {props.intervalProblems.join(" ")}
            </p>
          )}
        </div>
      </div>
    </Card>
  );
}
