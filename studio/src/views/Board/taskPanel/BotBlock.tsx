import { useEffect, useLayoutEffect, useMemo, useRef } from "react";

import type { BotEntryWithSchema } from "@/api/bots";
import { Button } from "@/components/ui/Button";
import { InlineBanner } from "@/components/ui/InlineBanner";
import { defaultStringFor } from "@/components/shared/VarFieldInput";
import { isVarMissing } from "@/lib/varValidation";
import { useAllBots, useBotsStore } from "@/store/bots";

import { BotArgsForm } from "../BotArgsForm";
import { BotPicker } from "../BotPicker";

import { BlockHeading } from "./fields";
import { useBotDraft } from "./issueDrafts";

// BotBlock is the one place of the Details tab that does NOT save by field
// (details-tab.md, "Блок «Bot»"): the bot and its arguments are edited as a
// whole and written by the block's own "Save" — one request, both replaced
// entirely (an empty bot and {} clear them). Save refuses while a required
// argument of the chosen bot is empty. A poll never overwrites the unsaved
// state; a block without edits follows the server. When the server's values
// move under an unsaved edit, "Save" waits for "Keep mine" or "Take new"
// (header-description-bot.md). An unsaved block is dropped without a warning
// when the issue changes or the panel closes (ОВ-11).
export function BotBlock() {
  const {
    shown,
    dirty,
    conflict,
    error,
    busy,
    change,
    revert,
    keepMine,
    takeNew,
    save,
    setError,
  } = useBotDraft();
  const bots = useAllBots();
  const botsError = useBotsStore((s) => s.error);
  const fetchBots = useBotsStore((s) => s.fetch);
  useEffect(() => {
    if (bots === null) void fetchBots();
  }, [bots, fetchBots]);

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

  // Either choice hands the focus to "Save", once it is enabled again.
  const saveRef = useRef<HTMLButtonElement>(null);
  const focusSave = useRef(false);
  useLayoutEffect(() => {
    if (!focusSave.current || conflict) return;
    focusSave.current = false;
    saveRef.current?.focus();
  });
  const choose = (choice: () => void) => {
    focusSave.current = true;
    choice();
  };

  return (
    <div
      className="rounded border border-border-default bg-surface-1 p-2 space-y-2"
      onKeyDown={(e) => {
        // Esc reverts the part of the block the focus is in — the bot, or the
        // arguments — to the server's value; with nothing unsaved it bubbles
        // and closes the panel.
        if (e.key !== "Escape" || !dirty) return;
        const inArgs = (e.target as HTMLElement).closest("[data-bot-args]") !== null;
        e.preventDefault();
        e.stopPropagation();
        revert(inArgs ? "args" : "bot");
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
            onChange={(bot) => change({ bot, args: shown.args })}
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
          onChange={(args) => change({ bot: shown.bot, args })}
        />
      </div>

      {error && (
        <InlineBanner tone="danger" layout="inline" role="alert">
          {error}
        </InlineBanner>
      )}
      {conflict && (
        <InlineBanner tone="warning" layout="inline" role="alert">
          <p>The bot or its arguments changed on the server while you were editing.</p>
          <div className="mt-2 flex flex-wrap gap-2">
            <Button size="sm" variant="secondary" onClick={() => choose(keepMine)}>
              Keep mine
            </Button>
            <Button size="sm" variant="secondary" onClick={() => choose(takeNew)}>
              Take new
            </Button>
          </div>
        </InlineBanner>
      )}
      <div className="flex justify-end">
        <Button
          ref={saveRef}
          type="button"
          size="sm"
          variant="primary"
          loading={busy}
          disabled={conflict}
          onClick={() => {
            if (requiredMissing) setError("Required bot arguments are missing.");
            else void save();
          }}
        >
          Save
        </Button>
      </div>
    </div>
  );
}
