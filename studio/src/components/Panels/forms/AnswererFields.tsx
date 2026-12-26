import type { AnswererControls, AskChannelPolicy, InteractionContext } from "@/api/types";
import {
  INTERACTION_CONTEXT_HELP,
  INTERACTION_CONTEXT_OPTIONS,
  ON_ASK_CHANNEL_MISSING_HELP,
  ON_ASK_CHANNEL_MISSING_OPTIONS,
} from "@/lib/dslOptions";
import { NumberField, SelectField, TextField } from "./FormField";

interface Props {
  /** Whose declaration is edited: "agent" covers judge too. A human node has
   *  no chain of auto-answers and no ask_user channel, so it shows neither the
   *  depth nor the channel policy; a value it carries stays untouched. */
  owner: "agent" | "human" | "workflow";
  value: AnswererControls;
  onChange: (updates: Partial<AnswererControls>) => void;
}

// The answerer controls of an llm / llm_or_human interaction. An emptied
// field writes `undefined` (the key leaves the document); a typed 0 is kept,
// because it lifts the ceiling.
export default function AnswererFields({ owner, value, onChange }: Props) {
  const onWorkflow = owner === "workflow";
  const onHuman = owner === "human";
  const unset = (fallback: string) =>
    onWorkflow
      ? `-- unset (default: ${fallback}) --`
      : `-- inherit workflow (default: ${fallback}) --`;
  const empty = onWorkflow
    ? "Empty means the default."
    : "Empty inherits the workflow's value, else the default.";

  return (
    <>
      <SelectField
        label="Interaction Context"
        value={value.interaction_context ?? ""}
        onChange={(v) =>
          onChange({ interaction_context: (v || undefined) as InteractionContext | undefined })
        }
        options={INTERACTION_CONTEXT_OPTIONS}
        allowEmpty
        emptyLabel={unset("none")}
        help={INTERACTION_CONTEXT_HELP}
      />
      {!onHuman && (
        <NumberField
          label="Interaction Max Depth"
          value={value.interaction_max_depth}
          onChange={(v) => onChange({ interaction_max_depth: v })}
          min={0}
          placeholder="default: 5"
          help={`Ceiling on consecutive auto-answers: N admits N+1 in a row. Default: 5; 0 lifts the ceiling. ${empty}`}
        />
      )}
      <NumberField
        label="Interaction Max Cost (USD)"
        value={value.interaction_max_cost_usd}
        onChange={(v) => onChange({ interaction_max_cost_usd: v })}
        min={0}
        placeholder="default: 0.50"
        help={`Ceiling on the spend of one answer at interaction_context: agent. Default: 0.50; 0 lifts the ceiling. ${empty}`}
      />
      <TextField
        label="Interaction Timeout"
        value={value.interaction_timeout ?? ""}
        onChange={(v) => onChange({ interaction_timeout: v || undefined })}
        placeholder="default: 180s"
        help={`Ceiling on the duration of one answer at interaction_context: agent, a Go duration such as 90s. Default: 180s; 0 lifts the ceiling. ${empty}`}
      />
      {!onHuman && (
        <SelectField
          label="On Ask Channel Missing"
          value={value.on_ask_channel_missing ?? ""}
          onChange={(v) =>
            onChange({ on_ask_channel_missing: (v || undefined) as AskChannelPolicy | undefined })
          }
          options={ON_ASK_CHANNEL_MISSING_OPTIONS}
          allowEmpty
          emptyLabel={unset("fail")}
          help={ON_ASK_CHANNEL_MISSING_HELP}
        />
      )}
    </>
  );
}
