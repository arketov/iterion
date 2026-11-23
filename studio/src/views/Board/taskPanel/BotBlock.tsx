import { useEffect, useMemo, useState } from "react";

import type { BotEntryWithSchema } from "@/api/bots";
import { Button } from "@/components/ui/Button";
import { InlineBanner } from "@/components/ui/InlineBanner";
import { defaultStringFor } from "@/components/shared/VarFieldInput";
import { isVarMissing } from "@/lib/varValidation";
import { useAllBots, useBotsStore } from "@/store/bots";

import { BotArgsForm } from "../BotArgsForm";
import { BotPicker } from "../BotPicker";

import { BlockHeading } from "./fields";
import { usePanel } from "./panelContext";
import { refusalText } from "./writeRefusal";

// The server's own stamp about what a card's run targets (webhook clone URL,
// BYOK overrides…): it keeps these through a write and the panel neither shows
// nor sends them.
const RESERVED_ARG_PREFIX = "__iterion_";

function visibleArgs(args: Record<string, string> | undefined): Record<string, string> {
  const out: Record<string, string> = {};
  for (const [k, v] of Object.entries(args ?? {})) {
    if (!k.startsWith(RESERVED_ARG_PREFIX)) out[k] = v;
  }
  return out;
}

interface BotDraft {
  bot: string;
  args: Record<string, string>;
}

const sameArgs = (a: Record<string, string>, b: Record<string, string>): boolean => {
  const ka = Object.keys(a);
  return ka.length === Object.keys(b).length && ka.every((k) => a[k] === b[k]);
};

// BotBlock is the one place of the Details tab that does NOT save by field
// (details-tab.md, "Блок «Bot»"): the bot and its arguments are edited as a
// whole and written by the block's own "Save" — one request, both replaced
// entirely (an empty bot and {} clear them). Save refuses while a required
// argument of the chosen bot is empty. A poll never overwrites the unsaved
// state; a block without edits follows the server. An unsaved block is dropped
// without a warning when the issue changes or the panel closes (ОВ-11).
export function BotBlock() {
  const { issue, write } = usePanel();
  const bots = useAllBots();
  const botsError = useBotsStore((s) => s.error);
  const fetchBots = useBotsStore((s) => s.fetch);
  useEffect(() => {
    if (bots === null) void fetchBots();
  }, [bots, fetchBots]);

  const server = useMemo<BotDraft>(
    () => ({ bot: issue.bot ?? "", args: visibleArgs(issue.bot_args) }),
    [issue.bot, issue.bot_args],
  );
  const [edit, setEdit] = useState<BotDraft | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const shown = edit ?? server;

  const selectedBot: BotEntryWithSchema | null = useMemo(() => {
    if (!shown.bot || !bots) return null;
    return bots.find((b) => b.name === shown.bot || b.path === shown.bot) ?? null;
  }, [shown.bot, bots]);

  const requiredMissing = useMemo(() => {
    if (!selectedBot?.vars?.fields) return false;
    return selectedBot.vars.fields.some((f) =>
      isVarMissing(f, shown.args[f.name] ?? defaultStringFor(f)),
    );
  }, [selectedBot, shown.args]);

  const dirty =
    edit !== null && (edit.bot !== server.bot || !sameArgs(edit.args, server.args));

  const save = async () => {
    if (busy) return;
    if (requiredMissing) {
      setError("Required bot arguments are missing.");
      return;
    }
    setBusy(true);
    setError(null);
    try {
      await write({ bot: shown.bot.trim(), bot_args: shown.args });
      setEdit(null);
    } catch (e) {
      setError(refusalText(e));
    } finally {
      setBusy(false);
    }
  };

  return (
    <div
      aria-label="Bot"
      className="rounded border border-border-default bg-surface-1 p-2 space-y-2"
      onKeyDown={(e) => {
        // Esc reverts the part of the block the focus is in — the bot, or the
        // arguments — to the last saved state; with nothing unsaved it bubbles
        // and closes the panel.
        if (e.key !== "Escape" || !dirty || !edit) return;
        const inArgs = (e.target as HTMLElement).closest("[data-bot-args]") !== null;
        e.preventDefault();
        e.stopPropagation();
        setError(null);
        const next: BotDraft = inArgs
          ? { bot: edit.bot, args: server.args }
          : { bot: server.bot, args: edit.args };
        setEdit(
          next.bot === server.bot && sameArgs(next.args, server.args) ? null : next,
        );
      }}
    >
      <div className="flex flex-wrap items-center gap-2">
        <BlockHeading>Bot</BlockHeading>
        {requiredMissing && (
          <span className="text-micro text-warning-fg">Required arguments missing</span>
        )}
        {dirty && <span className="text-micro text-fg-muted">Unsaved changes</span>}
      </div>

      <div>
        <p className="mb-1 text-xs text-fg-subtle">Bot</p>
        {botsError ? (
          <div className="text-xs text-warning-fg">Could not load bots: {botsError}</div>
        ) : bots == null ? (
          <div className="text-xs text-fg-subtle italic">Loading bots…</div>
        ) : bots.length === 0 ? (
          <div className="text-xs text-fg-subtle italic">
            No bots available. Create or import one on the Bots page, or put a bundle in
            the project&apos;s <code>bots/</code> folder.
          </div>
        ) : (
          <BotPicker
            value={shown.bot}
            bots={bots}
            onChange={(b) => {
              setError(null);
              setEdit({ bot: b, args: shown.args });
            }}
          />
        )}
        <p className="mt-1 text-micro text-fg-subtle">
          When set, this bot overrides the dispatcher&apos;s per-assignee or global workflow
          selection for this ticket.
        </p>
      </div>

      <div data-bot-args>
        <p className="mb-1 text-xs text-fg-subtle">Arguments</p>
        <BotArgsForm
          bot={shown.bot ? selectedBot : null}
          values={shown.args}
          onChange={(args) => {
            setError(null);
            setEdit({ bot: shown.bot, args });
          }}
        />
      </div>

      {error && (
        <InlineBanner tone="danger" layout="inline" role="alert">
          {error}
        </InlineBanner>
      )}
      <div className="flex justify-end">
        <Button type="button" size="sm" variant="primary" loading={busy} onClick={() => void save()}>
          Save
        </Button>
      </div>
    </div>
  );
}
