// What the five settings blocks share: the card with its problem count, the
// notes of one list (loading, empty, error with "Retry"), a list that collapses
// after ten items, the marks under a row, and the column-name picker of the
// import rules and the status map (spec/screens.md, "Источники данных",
// "Выбор названия колонки", "Доступность").

import { AlertTriangle, Check, Info } from "lucide-react";
import { useId, useState, type ReactNode } from "react";

import type { WeeekBinding } from "@/api/weeek";
import { Badge } from "@/components/ui/Badge";
import { Button } from "@/components/ui/Button";
import { Card } from "@/components/ui/Card";
import { InlineBanner } from "@/components/ui/InlineBanner";
import { Spinner } from "@/components/ui/Spinner";
import { failureText } from "./errorText";
import type { Mark } from "./rowMarks";
import { SearchPicker, type PickerOption } from "./SearchPicker";
import {
  findColumn,
  presenceOf,
  violationLine,
  type PlacedViolation,
  type SettingsEdits,
  type SettingsValues,
  type ViolationPlace,
} from "./settingsModel";
import { t } from "./texts";
import type { ColumnsState, ListState, SettingsLists } from "./useSettingsLists";

/** "view" is the summary, "edit" the fields, "locked" waits for a token. */
export type BlockMode = "view" | "edit" | "locked";

export interface BlockProps {
  mode: BlockMode;
  /** What the block shows: the saved settings in the summary, the form in edit. */
  values: SettingsValues;
  saved: SettingsValues;
  binding: WeeekBinding | null;
  lists: SettingsLists;
  violations: PlacedViolation[];
  /** A save is running: the fields are locked. */
  disabled: boolean;
  /** An edit of the operator; `touched` drops the violations it answers. */
  change: (patch: SettingsEdits, touched?: (place: ViolationPlace) => boolean) => void;
  /** Gives focus to an element of the form once it is rendered. */
  focus: (elementId: string) => void;
}

export function BlockCard(props: { title: string; problems?: number; children: ReactNode }) {
  const id = useId();
  return (
    <Card role="region" aria-labelledby={id} className="space-y-3 text-label">
      <header className="flex flex-wrap items-center justify-between gap-2">
        <h2 id={id} className="text-sm font-semibold text-fg-default">
          {props.title}
        </h2>
        {!!props.problems && (
          <Badge variant="danger" size="md">
            {t("block.problems", { n: props.problems })}
          </Badge>
        )}
      </header>
      {props.children}
    </Card>
  );
}

/** The violations the form can show at one place, as text lines. */
export function linesAt(
  violations: PlacedViolation[],
  values: SettingsValues,
  match: (place: ViolationPlace) => boolean,
): string[] {
  return violations.filter((p) => match(p.place)).map((p) => violationLine(p, values));
}

/** Loading, empty and error notes of one list, with its own "Retry". */
export function ListNote(props: {
  list: ListState<unknown>;
  onRetry: () => void;
  disabled: boolean;
  /** Shown while the list loads. */
  loadingText?: string;
  /** Shown when the list came back empty. */
  emptyText?: string;
  /** False for the second place of one list: its state is announced once. */
  announce?: boolean;
}) {
  const { list } = props;
  const announce = props.announce ?? true;
  if (list.status === "loading") {
    return (
      <p className="flex items-center gap-2 text-micro text-fg-muted" role={announce ? "status" : undefined}>
        <span aria-hidden="true">
          <Spinner size="xs" />
        </span>
        {props.loadingText ?? t("list.loading")}
      </p>
    );
  }
  if (list.status === "ok" && list.items.length === 0 && props.emptyText) {
    return <p className="text-micro text-fg-muted">{props.emptyText}</p>;
  }
  if (list.status !== "error") return null;
  const detail = list.failure ? failureText(list.failure)?.text : null;
  const body = (
    <>
      <p>{t("address.listError")}</p>
      {detail && <p className="mt-1">{detail}</p>}
    </>
  );
  return (
    <InlineBanner
      tone="danger"
      layout="inline"
      role={announce ? "alert" : "status"}
      action={
        <Button size="sm" variant="secondary" onClick={props.onRetry} disabled={props.disabled}>
          {t("action.retry")}
        </Button>
      }
    >
      {body}
    </InlineBanner>
  );
}

/** A list shown whole, or its first ten items with "Show all" (nothing is lost). */
export function CollapsibleList(props: {
  items: ReactNode[];
  limit?: number;
  className?: string;
  label?: string;
}) {
  const [all, setAll] = useState(false);
  const limit = props.limit ?? 10;
  const long = props.items.length > limit;
  const shown = long && !all ? props.items.slice(0, limit) : props.items;
  return (
    <div className="space-y-1">
      <ul className={props.className ?? "space-y-1"} aria-label={props.label}>
        {shown}
      </ul>
      {long && (
        <Button size="sm" variant="ghost" aria-expanded={all} onClick={() => setAll(!all)}>
          {all ? t("list.showLess") : t("list.showAll", { n: props.items.length })}
        </Button>
      )}
    </div>
  );
}

const MARK_CLASS = { warning: "text-warning-fg", info: "text-info-fg", neutral: "text-fg-muted" } as const;
const MARK_ICON = { warning: AlertTriangle, info: Info, neutral: Check } as const;

/** The marks under a row: text with an icon, never a colour alone. */
export function RowMarks({ marks, idPrefix, muted }: { marks: Mark[]; idPrefix: string; muted?: boolean }) {
  const [open, setOpen] = useState<string | null>(null);
  return (
    <>
      {marks.map((mark) => {
        const Icon = MARK_ICON[mark.tone];
        return (
          <div key={mark.id} className={`text-micro ${muted ? "text-fg-muted" : MARK_CLASS[mark.tone]}`}>
            <p id={`${idPrefix}-${mark.id}`} className="flex items-start gap-1">
              <Icon className="mt-0.5 h-3 w-3 shrink-0" aria-hidden />
              <span>{mark.text}</span>
            </p>
            {mark.boards && (
              <>
                <Button
                  size="sm"
                  variant="ghost"
                  aria-expanded={open === mark.id}
                  // The mark names the row's case: it tells these buttons apart.
                  aria-describedby={`${idPrefix}-${mark.id}`}
                  onClick={() => setOpen(open === mark.id ? null : mark.id)}
                >
                  {t("union.showBoards")}
                </Button>
                {open === mark.id && <p>{mark.boards}</p>}
              </>
            )}
          </div>
        );
      })}
    </>
  );
}

/** The error lines of a row or a field. */
export function Problems({ messages }: { messages: { id: string; text: string }[] }) {
  return (
    <>
      {messages.map((m) => (
        <p key={m.id} id={m.id} className="text-micro text-danger-fg">
          {m.text}
        </p>
      ))}
    </>
  );
}

/** The ids of the messages that describe a field, or undefined for none. */
export function describedBy(...ids: (string | false | null | undefined)[]): string | undefined {
  const list = ids.filter((x): x is string => !!x);
  return list.length > 0 ? list.join(" ") : undefined;
}

/**
 * The column name of a row: one list of names over every board of the project,
 * each with where it is present; a name the list does not have can be typed.
 */
export function ColumnPicker(props: {
  id: string;
  labelledBy: string;
  describedBy?: string;
  invalid: boolean;
  disabled: boolean;
  value: string;
  columns: ColumnsState;
  onChange: (name: string) => void;
}) {
  const { columns, value } = props;
  const named = columns.items.filter((c) => c.name.trim() !== "");
  const options: PickerOption[] = named.map((c) => {
    const presence = presenceOf(c.name, columns.items);
    const where =
      presence.off.length === 0
        ? t("union.everyBoard")
        : t("union.someBoards", { n: presence.on.length, m: presence.total });
    return {
      id: c.name,
      label: c.name,
      detail:
        presence.on.length <= 3 && presence.on.length > 0
          ? `${where} · ${t("union.boards", { boards: presence.on.join(", ") })}`
          : where,
      note:
        presence.duplicateOn.length > 0 ? t("union.duplicate", { board: presence.duplicateOn.join(", ") }) : undefined,
    };
  });

  const status =
    columns.status === "loading"
      ? t("union.loading")
      : columns.status === "error"
        ? t("address.listError")
        : columns.status === "ok" && named.length === 0
          ? t("union.empty")
          : null;

  return (
    <SearchPicker
      id={props.id}
      labelledBy={props.labelledBy}
      describedBy={props.describedBy}
      invalid={props.invalid}
      disabled={props.disabled}
      busy={columns.status === "loading"}
      text={value || t("address.choose")}
      empty={value === ""}
      options={options}
      selectedId={findColumn(value, named)?.name ?? null}
      status={status}
      onPick={props.onChange}
      typed={{
        offer: (q) => (findColumn(q, named) ? null : t("union.typed", { name: q })),
        onPick: props.onChange,
      }}
    />
  );
}
