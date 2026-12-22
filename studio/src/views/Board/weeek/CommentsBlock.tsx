// The "Comments" block of the WEEEK sync screen (spec/screens.md, "Блок
// «Комментарии»"): the two directions, both off on a new binding, and the
// prefix of comments sent to WEEEK. The template is checked by the SERVER only:
// a second parser here could disagree with it.

import { useId, useRef } from "react";

import { Button } from "@/components/ui/Button";
import { Checkbox } from "@/components/ui/Checkbox";
import { Input } from "@/components/ui/Input";
import { BlockCard, describedBy, linesAt, type BlockProps } from "./blockParts";
import { t } from "./texts";
import { absoluteWhen } from "./weeekTime";

/** The variables of the template, each with what it stands for. */
const PREFIX_VARIABLES = [
  { variable: "{{bot}}", key: "comments.var.bot" },
  { variable: "{{author}}", key: "comments.var.author" },
  { variable: "{{state}}", key: "comments.var.state" },
] as const;

export function CommentsBlock(props: BlockProps) {
  const ids = useId();
  const { mode, values, saved, binding } = props;
  const inputRef = useRef<HTMLInputElement>(null);
  const title = t("comments.heading");

  if (mode === "locked") {
    return (
      <BlockCard title={title}>
        <p className="text-micro text-fg-muted">{t("block.needsToken")}</p>
      </BlockCard>
    );
  }

  // The moment a direction was turned on is the server's: nothing is shown for one not saved yet.
  const since = (on: boolean, savedOn: boolean, at: string | undefined) =>
    on && savedOn && at ? (
      // Indented under its checkbox in the form; the summary has none.
      <p className={`text-micro text-fg-muted ${mode === "edit" ? "pl-5" : ""}`}>
        {t("comments.since", { when: absoluteWhen(at) })}
      </p>
    ) : null;
  const fromSince = since(values.commentsFrom, saved.commentsFrom, binding?.comments_from_weeek_since);
  const toSince = since(values.commentsTo, saved.commentsTo, binding?.comments_to_weeek_since);

  if (mode === "view") {
    return (
      <BlockCard title={title}>
        <p>
          {values.commentsFrom || values.commentsTo
            ? t("comments.summary", {
                a: values.commentsFrom ? t("common.on") : t("common.off"),
                b: values.commentsTo ? t("common.on") : t("common.off"),
                prefix: values.prefix || t("comments.prefix.default"),
              })
            : t("comments.summary.off")}
        </p>
        {fromSince}
        {toSince}
      </BlockCard>
    );
  }

  const lines = linesAt(props.violations, values, (p) => p.at === "field" && p.field === "comment_prefix");
  const setPrefix = (prefix: string) =>
    props.change({ prefix }, (p) => p.at === "field" && p.field === "comment_prefix");

  // At the cursor (over the selection, if any); the cursor lands after the variable.
  const insert = (variable: string) => {
    const input = inputRef.current;
    const start = input?.selectionStart ?? values.prefix.length;
    const end = input?.selectionEnd ?? start;
    setPrefix(values.prefix.slice(0, start) + variable + values.prefix.slice(end));
    requestAnimationFrame(() => {
      input?.focus();
      input?.setSelectionRange(start + variable.length, start + variable.length);
    });
  };

  return (
    <BlockCard title={title} problems={lines.length}>
      <p className="text-micro text-fg-muted">{t("comments.lead")}</p>

      <Checkbox
        label={t("comments.fromWeeek")}
        checked={values.commentsFrom}
        disabled={props.disabled}
        aria-describedby={`${ids}-from-hint`}
        onChange={(e) => props.change({ commentsFrom: e.target.checked })}
      />
      <p id={`${ids}-from-hint`} className="pl-5 text-micro text-fg-muted">
        {t("comments.fromWeeek.hint")}
      </p>
      {fromSince}

      <Checkbox
        label={t("comments.toWeeek")}
        checked={values.commentsTo}
        disabled={props.disabled}
        aria-describedby={`${ids}-to-hint`}
        onChange={(e) => props.change({ commentsTo: e.target.checked })}
      />
      <p id={`${ids}-to-hint`} className="pl-5 text-micro text-fg-muted">
        {t("comments.toWeeek.hint")}
      </p>
      {toSince}

      <div className="space-y-1">
        <label htmlFor={`${ids}-prefix`} className="block text-micro font-medium text-fg-default">
          {t("comments.prefix")}
        </label>
        <Input
          id={`${ids}-prefix`}
          ref={inputRef}
          size="md"
          className="font-mono"
          autoComplete="off"
          spellCheck={false}
          placeholder={t("comments.prefix.default")}
          value={values.prefix}
          disabled={props.disabled}
          error={lines.length > 0}
          aria-describedby={describedBy(`${ids}-prefix-hint`, lines.length > 0 && `${ids}-prefix-problem`)}
          onChange={(e) => setPrefix(e.target.value)}
        />
        {lines.length > 0 && (
          <p id={`${ids}-prefix-problem`} className="text-micro text-danger-fg">
            {lines.join(" ")}
          </p>
        )}
        <p id={`${ids}-prefix-hint`} className="text-micro text-fg-muted">
          {t("comments.prefix.hint")}
        </p>
        <ul className="space-y-1">
          {PREFIX_VARIABLES.map(({ variable, key }) => (
            <li key={variable} className="flex flex-wrap items-center gap-2">
              <Button size="sm" variant="secondary" disabled={props.disabled} onClick={() => insert(variable)}>
                {t("comments.prefix.insert", { variable })}
              </Button>
              <span className="text-micro text-fg-muted">{t(key)}</span>
            </li>
          ))}
        </ul>
        <p className="text-micro text-fg-muted">{t("comments.prefix.escape")}</p>
        <p className="text-micro text-fg-muted">{t("comments.prefix.example")}</p>
        {!values.commentsTo && <p className="text-micro text-fg-muted">{t("comments.prefix.onlyTo")}</p>}
      </div>
    </BlockCard>
  );
}
