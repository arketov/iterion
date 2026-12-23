// The confirmations of the settings form (spec/screens.md, "Диалоги
// подтверждения"): D1 first enable, D2 change of the project, D3 a save that
// widens the import, D4 comments going to WEEEK. Several questions of one save
// merge into one dialog with one confirmation. No dialog names how many cards
// will be created: there is no preview.

import type { ReactNode } from "react";

import type { WeeekBinding } from "@/api/weeek";
import type { ConfirmOptions } from "@/hooks/useConfirm";
import { memberName, wideningReasons, type SettingsValues, type Widening } from "./settingsModel";
import { t } from "./texts";

interface Question {
  title: string;
  message: ReactNode;
  confirmLabel: string;
}

/** The widening question: the reasons as a list inside the sentence's place. */
function widenMessage(reasons: Widening[]): ReactNode {
  const [before = "", after = ""] = t("dialog.widen.body").split("{changes}");
  return (
    <div className="space-y-1">
      <p>{before.trim()}</p>
      <ul className="list-disc pl-4">
        {reasons.map((r) => (
          <li key={r}>{t(`widen.${r}`)}</li>
        ))}
      </ul>
      <p>{after.replace(/^\.\s*/, "")}</p>
    </div>
  );
}

/**
 * What a save must ask, or null. `saved` is null for a new binding; `project`
 * is the name of the project the form holds.
 */
export function saveQuestion(
  saved: SettingsValues | null,
  next: SettingsValues,
  project: string,
): ConfirmOptions | null {
  const questions: Question[] = [];
  if (saved && saved.projectId !== next.projectId) {
    // A change of the project already says the first pass creates cards.
    questions.push({
      title: t("dialog.project.title", { project }),
      message: <p>{t("dialog.project.body")}</p>,
      confirmLabel: t("dialog.project.confirm"),
    });
  } else if (saved) {
    const reasons = wideningReasons(saved, next);
    if (reasons.length > 0) {
      questions.push({
        title: t("dialog.widen.title"),
        message: widenMessage(reasons),
        confirmLabel: t("dialog.widen.confirm"),
      });
    }
  }
  if (next.commentsTo && !saved?.commentsTo) {
    questions.push({
      title: t("dialog.commentsTo.title"),
      message: <p>{t("dialog.commentsTo.body")}</p>,
      confirmLabel: t("dialog.commentsTo.confirm"),
    });
  }
  const [first] = questions;
  if (!first) return null;
  if (questions.length === 1) return first;
  return {
    title: first.title,
    confirmLabel: first.confirmLabel,
    message: (
      <ul className="list-disc space-y-2 pl-4">
        {questions.map((q) => (
          <li key={q.title}>{q.message}</li>
        ))}
      </ul>
    ),
  };
}

/** D1: what the first pass of this binding will do. */
export function enableQuestion(binding: WeeekBinding): ConfirmOptions {
  const project = binding.project_name || t("address.unnamedProject", { id: binding.project_id });
  const rules = binding.import_rules ?? [];
  const members = binding.assignee_members ?? [];
  let scope: string;
  if (rules.length === 0) scope = t("dialog.enable.scopeNoRules");
  else if (binding.assignee_filter && members.length === 0) scope = t("dialog.enable.scopeNoMembers");
  else {
    scope = t("dialog.enable.scopeAll", {
      rules: rules.map((r) => `${r.column_name} → ${r.state}`).join("; "),
      filter: binding.assignee_filter
        ? t("filter.summary", { members: members.map(memberName).join(", ") })
        : t("filter.summaryOff"),
    });
  }
  return {
    title: t("dialog.enable.title", { project }),
    message: (
      <div className="space-y-2">
        <p>{scope}</p>
        {binding.comments_from_weeek && <p>{t("dialog.enable.copy")}</p>}
        <p>{t("dialog.enable.writes")}</p>
      </div>
    ),
    confirmLabel: t("dialog.enable.confirm"),
  };
}
