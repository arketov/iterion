import { useId, useState } from "react";

import { Checkbox } from "@/components/ui/Checkbox";

import { APPLIES_ON_SAVE } from "./agentKeys";
import { ColumnNameInput } from "./ColumnNameInput";
import { EMPTY_HINTS, type HintSource } from "./hintSource";
import { Field } from "./SettingsDrawer";
import {
  DEFAULT_COMPLETED_STATE,
  DEFAULT_FAILED_STATE,
  DEFAULT_RUNNING_STATE,
  buildStateField,
  readStateField,
  type StateEditor,
  type StateKey,
} from "./stateFields";

interface StateFieldSpec {
  /** The visible label; also the name of the field. */
  label: string;
  /** The name of the field in the name of its "none (disabled)" box. */
  noun: string;
  /** The server default, shown while the field is empty. */
  placeholder: string;
  hint: string;
}

const SPECS: Record<StateKey, StateFieldSpec> = {
  running_state: {
    label: "Running state",
    noun: "running state",
    placeholder: DEFAULT_RUNNING_STATE,
    hint:
      "The column a card is moved to when the dispatcher takes it. " +
      "Empty means the default shown in the field. " +
      "none (disabled): the card is not moved when taken and stays in its queue column. " +
      APPLIES_ON_SAVE,
  },
  completed_state: {
    label: "Completed state",
    noun: "completed state",
    placeholder: DEFAULT_COMPLETED_STATE,
    hint:
      "The column a card is moved to after a run finishes cleanly. " +
      "Empty means the default shown in the field. " +
      "none (disabled): the card is not moved after a successful run. " +
      APPLIES_ON_SAVE,
  },
  failed_state: {
    label: "Failed state",
    noun: "failed state",
    placeholder: DEFAULT_FAILED_STATE,
    hint:
      "The column a card is moved to when its attempts run out (see Max attempts). " +
      "Empty means the default shown in the field. " +
      "none (disabled): the card does not go to a terminal column and retries continue without limit. " +
      APPLIES_ON_SAVE,
  },
};

/**
 * StateField edits one of agent.running_state, completed_state, failed_state:
 * a text field with column-name suggestions and a "none (disabled)" box. The
 * text and the box live in local state, so a name typed before the box is
 * switched on comes back when it is switched off. The control is untouched
 * until its first change event and writes nothing before that; after it, every
 * event hands the owner the value assembled from the whole state (undefined =
 * no key). A pick from the suggestion list is an ordinary change event.
 */
export function StateField({
  stateKey,
  value,
  onChange,
  hints = EMPTY_HINTS,
  warning,
}: {
  stateKey: StateKey;
  /** The saved value of the key as read from the config. */
  value: unknown;
  /** The value of the key after a change; undefined means the key is removed. */
  onChange: (v: string | undefined) => void;
  /** Where column names come from: the suggestions of the text field. */
  hints?: HintSource;
  /** The text of a warning shown under the field and described by it, if any. */
  warning?: string | null;
}) {
  const spec = SPECS[stateKey];
  const [editor, setEditor] = useState<StateEditor>(() => readStateField(value));
  const uid = useId();
  const controlId = `${uid}-control`;
  const hintId = `${uid}-hint`;
  const warningId = `${uid}-warning`;
  // With the box on the warning is gone anyway (the working config holds none);
  // the guard keeps the text and its description in step within one render.
  const warn = editor.none ? null : (warning ?? null);

  const commit = (next: StateEditor) => {
    setEditor(next);
    onChange(buildStateField(next));
  };

  return (
    <Field label={spec.label} controlId={controlId} hintId={hintId} hint={spec.hint}>
      <div className="flex items-center gap-3">
        <div className="min-w-0 flex-1">
          <ColumnNameInput
            id={controlId}
            size="sm"
            names={hints.names}
            aria-describedby={warn ? `${warningId} ${hintId}` : hintId}
            // The box on: the field is inactive and empty, with no placeholder
            // (the default does not apply under none); the text stays in the state.
            value={editor.none ? "" : editor.text}
            placeholder={editor.none ? undefined : spec.placeholder}
            disabled={editor.none}
            onChange={(e) => commit({ ...editor, text: e.target.value })}
          />
        </div>
        <Checkbox
          label="none (disabled)"
          aria-label={`none (disabled) for ${spec.noun}`}
          checked={editor.none}
          onChange={(e) => commit({ ...editor, none: e.target.checked })}
        />
      </div>
      {warn && (
        <p id={warningId} className="mt-1 text-xs text-warning-fg">
          {warn}
        </p>
      )}
    </Field>
  );
}
