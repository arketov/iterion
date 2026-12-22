import { useEffect, useMemo, useState } from "react";

import { type BotEntryWithSchema } from "@/api/bots";
import { forgeTeamRepoKey } from "@/api/forgeConnections";
import {
  type ExternalLinkInput,
  type NativeBoard,
  type NativeIssue,
} from "@/api/native";
import { Badge } from "@/components/ui/Badge";
import { Button } from "@/components/ui/Button";
import { Dialog } from "@/components/ui/Dialog";
import { InlineBanner } from "@/components/ui/InlineBanner";
import { Tabs } from "@/components/ui/Tabs";
import { defaultStringFor } from "@/components/shared/VarFieldInput";
import { useActiveRepo } from "@/hooks/useActiveRepo";
import { useAsyncAction } from "@/hooks/useAsyncAction";
import { isVarMissing } from "@/lib/varValidation";
import { useAllBots, useBotsStore } from "@/store/bots";

import { BotTab } from "./issueModal/BotTab";
import { RepositoryField } from "./issueModal/RepositoryField";
import { TicketTab } from "./issueModal/TicketTab";

// IssueDraft widens Partial<NativeIssue> for the modal's onSubmit callback:
// `external` carries the operator's picker input (no server-populated
// number/url yet), which is not assignable to NativeIssue.external.
export type IssueDraft = Partial<Omit<NativeIssue, "external">> & {
  external?: ExternalLinkInput;
};

interface Props {
  board: NativeBoard;
  onSubmit: (input: IssueDraft) => Promise<void> | void;
  onClose: () => void;
  // Existing assignees across the board, seeding the assignee autocomplete.
  allAssignees: string[];
  // The column the new card starts in. A default only: the State picker stays
  // editable. Absent, or not a column of this board, means the first column.
  initialState?: string;
}

// IssueModal is the "New issue" dialog. An existing issue is shown and edited
// in the board's task panel (views/Board/taskPanel), not here.
export default function IssueModal({
  board,
  onSubmit,
  onClose,
  allAssignees,
  initialState,
}: Props) {
  const [tab, setTab] = useState<"ticket" | "bot">("ticket");
  const [title, setTitle] = useState("");
  const [body, setBody] = useState("");
  const [state, setState] = useState(
    () =>
      board.states.find((s) => s.name === initialState)?.name ??
      board.states[0]?.name ??
      "",
  );
  const [labels, setLabels] = useState<string[]>([]);
  const [priority, setPriority] = useState(0);
  const [assignee, setAssignee] = useState("");
  const [bot, setBot] = useState("");
  const [botArgs, setBotArgs] = useState<Record<string, string>>({});
  const submitAction = useAsyncAction();
  const [fields, setFields] = useState<Record<string, string>>(() => {
    const out: Record<string, string> = {};
    for (const f of board.fields ?? []) out[f.name] = "";
    return out;
  });

  // Repo-first scoping: the picker is fed by the same connected-repos list
  // the sidebar switcher uses (cloud-only, gated on `enabled`).
  const {
    activeRepo,
    overview,
    repos: connectedRepos,
    enabled: repoScopeEnabled,
  } = useActiveRepo();
  // A new card in cloud mode is pre-filled from the sidebar's active repo
  // (skipped in overview mode — the operator explicitly wants no default).
  const initialRepoKey = useMemo(() => {
    if (repoScopeEnabled && !overview && activeRepo) {
      return forgeTeamRepoKey(activeRepo);
    }
    return "";
  }, [repoScopeEnabled, overview, activeRepo]);
  const [repoKey, setRepoKey] = useState(initialRepoKey);
  // The connected repos may arrive after the dialog opens: follow the default.
  useEffect(() => {
    setRepoKey(initialRepoKey);
  }, [initialRepoKey]);

  // Bots catalog. Shared zustand store — fetched once across all consumers
  // (Home, BotPicker, Inspector, Catalog manager). Loading + error
  // surface separately so the Bot tab degrades gracefully.
  // One list for the picker: catalog bots + built-in recipes + single
  // .bot files (origin shown per row).
  const bots = useAllBots();
  const botsError = useBotsStore((s) => s.error);
  const fetchBots = useBotsStore((s) => s.fetch);
  useEffect(() => {
    if (bots === null) void fetchBots();
  }, [bots, fetchBots]);

  // Assignee suggestions: people already on the board plus every enabled
  // catalog bot — the dispatcher routes an assignee named like a bot to
  // that bot, so the operator picks it from the list instead of typing a
  // name from memory (a typo only shows as a card nobody takes).
  const assigneeOptions = useMemo(() => {
    const names = new Set(allAssignees);
    for (const b of bots ?? []) {
      if (b.origin !== "file" && b.enabled !== false) names.add(b.name);
    }
    return [...names].sort((a, b) => a.localeCompare(b));
  }, [allAssignees, bots]);

  const selectedBot: BotEntryWithSchema | null = useMemo(() => {
    if (!bot || !bots) return null;
    return bots.find((b) => b.name === bot || b.path === bot) ?? null;
  }, [bot, bots]);

  // Repository picker: only offered in cloud mode with at least one
  // connected repo. Outside cloud mode: no repo affordance.
  const repositoryField = useMemo(() => {
    if (!repoScopeEnabled || connectedRepos.length === 0) return undefined;
    return (
      <RepositoryField repos={connectedRepos} value={repoKey} onChange={setRepoKey} />
    );
  }, [repoScopeEnabled, connectedRepos, repoKey]);

  const botRequiredMissing = useMemo(() => {
    if (!selectedBot?.vars?.fields) return false;
    return selectedBot.vars.fields.some((f) =>
      isVarMissing(f, botArgs[f.name] ?? defaultStringFor(f)),
    );
  }, [selectedBot, botArgs]);

  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (submitAction.busy) return;
    if (botRequiredMissing) {
      setTab("bot");
      submitAction.setError("Required bot arguments are missing.");
      return;
    }
    const out: IssueDraft = {
      title: title.trim(),
      body: body.trim(),
      state,
      labels,
      priority,
      assignee: assignee.trim() || undefined,
      bot: bot.trim() || undefined,
      bot_args: Object.keys(botArgs).length > 0 ? botArgs : undefined,
    };
    const typedFields = coerceFields(board, fields);
    if (Object.keys(typedFields).length > 0) {
      out.fields = typedFields;
    }
    // Repo-first scoping: `external` is sent only when the picker was
    // available AND the operator picked a repo ("No repository" omits it).
    if (repositoryField && repoKey) {
      const picked = connectedRepos.find((r) => forgeTeamRepoKey(r) === repoKey);
      if (picked) {
        out.external = {
          provider: picked.provider,
          connection_id: picked.connection_id,
          repo: picked.repo_full_name,
        };
      }
    }
    await submitAction.run(() => Promise.resolve(onSubmit(out)));
  };

  return (
    <Dialog
      open
      onOpenChange={(o) => {
        if (!o) onClose();
      }}
      title="New issue"
      widthClass="max-w-[42rem]"
    >
      <form onSubmit={submit} className="max-h-[80vh] overflow-auto">
        <div className="px-4 pt-2">
          <Tabs
            value={tab}
            onValueChange={(v) => setTab(v as "ticket" | "bot")}
            items={[
              { value: "ticket", label: "Ticket" },
              {
                value: "bot",
                label: (
                  <span className="inline-flex items-center gap-1">
                    Bot
                    {bot && (
                      <Badge variant="accent" size="sm" className="font-mono">
                        {bot}
                      </Badge>
                    )}
                    {botRequiredMissing && (
                      <>
                        <span
                          role="img"
                          aria-label="Required arguments missing"
                          className="w-1.5 h-1.5 rounded-full bg-warning-fg"
                          title="Required arguments missing"
                        />
                        <span className="sr-only">Required arguments missing</span>
                      </>
                    )}
                  </span>
                ),
              },
            ]}
            panels={{
              ticket: (
                <TicketTab
                  board={board}
                  title={title}
                  setTitle={setTitle}
                  body={body}
                  setBody={setBody}
                  state={state}
                  setState={setState}
                  priority={priority}
                  setPriority={setPriority}
                  labels={labels}
                  setLabels={setLabels}
                  assignee={assignee}
                  setAssignee={setAssignee}
                  allAssignees={assigneeOptions}
                  fields={fields}
                  setFields={setFields}
                  repositoryField={repositoryField}
                />
              ),
              bot: (
                <BotTab
                  bots={bots}
                  botsError={botsError}
                  bot={bot}
                  setBot={setBot}
                  botArgs={botArgs}
                  setBotArgs={setBotArgs}
                  selectedBot={selectedBot}
                />
              ),
            }}
          />
        </div>

        {submitAction.error && (
          <div className="px-4 pb-2">
            <InlineBanner tone="danger" layout="inline">
              {submitAction.error}
            </InlineBanner>
          </div>
        )}
        <footer className="px-4 py-2.5 border-t border-border-default flex items-center justify-end bg-surface-0">
          <div className="flex items-center gap-2">
            <Button
              type="button"
              variant="secondary"
              size="sm"
              onClick={onClose}
              disabled={submitAction.busy}
            >
              Cancel
            </Button>
            <Button type="submit" variant="primary" size="sm" loading={submitAction.busy}>
              Create
            </Button>
          </div>
        </footer>
      </form>
    </Dialog>
  );
}

// coerceFields converts the modal's string-keyed state map into the
// typed shape the API expects (numbers, bools, etc.). Date fields are
// expected as RFC3339 strings — the datetime-local input emits
// "YYYY-MM-DDThh:mm" which is acceptable since the server stores it
// verbatim and only validates parseability.
function coerceFields(
  board: NativeBoard,
  raw: Record<string, string>,
): Record<string, unknown> {
  const out: Record<string, unknown> = {};
  for (const f of board.fields ?? []) {
    const v = raw[f.name];
    if (v == null || v === "") continue;
    switch (f.type) {
      case "number": {
        const n = Number(v);
        if (Number.isFinite(n)) out[f.name] = n;
        break;
      }
      case "bool":
        out[f.name] = v === "true";
        break;
      case "date":
        out[f.name] = v.includes("Z") || v.includes("+") ? v : v + ":00Z";
        break;
      default:
        out[f.name] = v;
    }
  }
  return out;
}
