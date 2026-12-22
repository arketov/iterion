import type { FormAnswer } from "@/lib/whats-next/questionForm";

// What an operator typed into an answer form, kept in the PAGE'S MEMORY ONLY,
// by run id (activity-tab.md, "Форма ответа"): it outlives the form's
// component — a switch of the panel tab, of the issue, the closing of the
// panel — and is gone on a page reload. Never written to the browser's storage
// and never sent anywhere before the submit button.
//
// A draft belongs to one pause: `signature` names the waiting node and the
// content of its questions. A different pause (the run answered and stopped
// again, or the questions changed) reads as no draft and the form starts clean;
// there is no partial carry-over between different sets of questions.

interface Draft {
  signature: string;
  answers: FormAnswer;
}

const drafts = new Map<string, Draft>();

export function answerDraftSignature(nodeId: string, questions: unknown): string {
  return `${nodeId}\u0000${JSON.stringify(questions ?? {})}`;
}

export function readAnswerDraft(runId: string, signature: string): FormAnswer | undefined {
  const d = drafts.get(runId);
  return d && d.signature === signature ? d.answers : undefined;
}

export function writeAnswerDraft(runId: string, signature: string, answers: FormAnswer): void {
  drafts.set(runId, { signature, answers });
}

// A successful submit, or a run that left "waiting for an answer".
export function clearAnswerDraft(runId: string): void {
  drafts.delete(runId);
}

// What a page reload does (tests).
export function resetAnswerDrafts(): void {
  drafts.clear();
}
