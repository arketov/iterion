import { useId, useState } from "react";

import { Checkbox } from "@/components/ui/Checkbox";
import { Input } from "@/components/ui/Input";

import { APPLIES_ON_SAVE } from "./agentKeys";
import { buildMaxAttempts, readMaxAttempts, type AttemptsEditor } from "./maxAttempts";
import { Field } from "./SettingsDrawer";

const MAX_ATTEMPTS_HINT =
  "Whole number, 1 or more. Empty means the default shown in the field. " +
  "Attempts are counted per card, and a restart after a stall uses one up. " +
  "When they run out, the card moves to the failed state; " +
  "if the failed state is none (disabled), retries continue without limit. " +
  "With No limit the dispatcher never gives up. " +
  APPLIES_ON_SAVE;

/**
 * MaxAttemptsField edits agent.max_attempts: a number field and a "No limit"
 * box. The text and the box live in local state, so a number typed before "No
 * limit" is switched on comes back when it is switched off. The control is
 * untouched until its first change event and writes nothing before that; after
 * it, every event hands the owner the value assembled from the whole state
 * (undefined = no key).
 */
export function MaxAttemptsField({
  value,
  onChange,
}: {
  /** The saved max_attempts as read from the config. */
  value: number | undefined;
  /** The value of the key after a change; undefined means the key is removed. */
  onChange: (v: number | undefined) => void;
}) {
  const [editor, setEditor] = useState<AttemptsEditor>(() => readMaxAttempts(value));
  const uid = useId();
  const controlId = `${uid}-attempts`;
  const hintId = `${uid}-attempts-hint`;

  const commit = (next: AttemptsEditor) => {
    setEditor(next);
    onChange(buildMaxAttempts(next));
  };

  return (
    <Field label="Max attempts" controlId={controlId} hintId={hintId} hint={MAX_ATTEMPTS_HINT}>
      <div className="flex items-center gap-3">
        <Input
          id={controlId}
          aria-describedby={hintId}
          size="sm"
          type="number"
          min={1}
          className="w-28 flex-none"
          // "No limit" on: the field is inactive and empty, with no placeholder
          // (a "10" would hint at a cap); the typed number stays in the state.
          value={editor.noLimit ? "" : editor.text}
          placeholder={editor.noLimit ? undefined : "10"}
          disabled={editor.noLimit}
          onChange={(e) => commit({ ...editor, text: e.target.value })}
        />
        <Checkbox
          label="No limit"
          checked={editor.noLimit}
          onChange={(e) => commit({ ...editor, noLimit: e.target.checked })}
        />
      </div>
    </Field>
  );
}
