import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";

import type { NativeIssue, NativeIssuePatch } from "@/api/native";

import {
  IssueDraftsContext,
  type BotDraft,
  type BotDraftApi,
  type DescriptionDraftApi,
} from "./issueDrafts";
import { refusalText } from "./writeRefusal";

/** The panel's write path for this issue: the written issue, or null when the
 *  panel had already moved on; throws the request's error on a refusal. */
type Save = (patch: NativeIssuePatch) => Promise<NativeIssue | null>;

// The server's own stamp about what a card's run targets (webhook clone URL,
// BYOK overrides…): it keeps these through a write and the panel neither shows,
// sends nor compares them.
const RESERVED_ARG_PREFIX = "__iterion_";

function botDraftOf(issue: NativeIssue): BotDraft {
  const args: Record<string, string> = {};
  for (const [k, v] of Object.entries(issue.bot_args ?? {})) {
    if (!k.startsWith(RESERVED_ARG_PREFIX)) args[k] = v;
  }
  return { bot: issue.bot ?? "", args };
}

// A key with an empty value and a missing key are different sets; order is not.
function sameBotDraft(a: BotDraft, b: BotDraft): boolean {
  const keys = Object.keys(a.args);
  return (
    a.bot === b.bot &&
    keys.length === Object.keys(b.args).length &&
    keys.every((k) => a.args[k] === b.args[k])
  );
}

function useDescriptionState(
  issue: NativeIssue,
  deleted: boolean,
  save: Save,
): DescriptionDraftApi {
  const server = issue.body ?? "";
  const [open, setOpen] = useState(false);
  const [draft, setDraftState] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [pending, setPending] = useState(0);
  // Mirrored in a ref: a blur raised while Esc removes the field must already
  // see that nothing is left to write.
  const draftRef = useRef<string | null>(null);
  const focused = useRef(false);
  const inFlight = useRef(0);
  /** The text of the newest write, what the server holds once all answered. */
  const sent = useRef("");
  /** Bumped by Esc and "Edit": an answer to an earlier editing is not applied
   *  to the field. */
  const session = useRef(0);

  const setDraft = (next: string | null) => {
    draftRef.current = next;
    setDraftState(next);
  };
  const close = () => {
    setOpen(false);
    setDraft(null);
    setError(null);
  };

  const send = async (raw: string, text: string) => {
    const at = session.current;
    sent.current = text;
    setPending(++inFlight.current);
    setError(null);
    try {
      await save({ body: text });
      setPending(--inFlight.current);
      // Text changed after the request left stays unsaved.
      if (session.current !== at || sent.current !== text || draftRef.current !== raw) return;
      setDraft(null);
      setError(null);
      if (!focused.current) setOpen(false);
    } catch (e) {
      setPending(--inFlight.current);
      // A newer write is on its way: its answer decides.
      if (session.current === at && inFlight.current === 0) setError(refusalText(e));
    }
  };

  // "The field closes once the focus is outside it and nothing is unsaved": the
  // server can catch up with the typed text on its own.
  useEffect(() => {
    if (!open || focused.current || pending > 0) return;
    if (draft !== null && draft.trim() === server.trim()) close();
  });

  return {
    open,
    draft,
    error,
    edit: () => {
      session.current++;
      setDraft(null);
      setError(null);
      setOpen(true);
      focused.current = true;
    },
    // Coming back into the field is as much a fact as leaving it: an answer
    // must not close the editor under the cursor.
    focus: () => {
      focused.current = true;
    },
    change: (text) => {
      focused.current = true;
      setDraft(text);
      setError(null);
    },
    leave: (stillFocused) => {
      focused.current = stillFocused;
      if (deleted) return;
      const raw = draftRef.current;
      if (raw !== null) {
        const text = raw.trim();
        const expected = inFlight.current > 0 ? sent.current : server.trim();
        if (text !== expected) {
          void send(raw, text);
          return;
        }
        if (inFlight.current > 0) return;
      }
      if (!stillFocused) close();
    },
    discard: () => {
      session.current++;
      close();
    },
  };
}

interface BotEdit {
  edit: BotDraft | null;
  /** The server's values at the moment the unsaved edit appeared. */
  base: BotDraft | null;
}

const NO_EDIT: BotEdit = { edit: null, base: null };

function useBotState(issue: NativeIssue, save: Save): BotDraftApi {
  const server = useMemo(() => botDraftOf(issue), [issue]);
  const [{ edit, base }, setState] = useState<BotEdit>(NO_EDIT);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const shown = edit ?? server;
  const dirty = edit !== null && !sameBotDraft(edit, server);

  // An edit equal to the server's values is no edit any more: the block follows
  // the server from here on. Not while "Save" is in flight — what the operator
  // changes after pressing it stays unsaved against the answer.
  useEffect(() => {
    if (busy || edit === null || dirty) return;
    setState(NO_EDIT);
    setError(null);
  }, [busy, edit, dirty]);

  return {
    shown,
    dirty,
    conflict: !busy && dirty && base !== null && !sameBotDraft(server, base),
    error,
    busy,
    setError,
    change: (next) => {
      setError(null);
      setState((s) => ({ edit: next, base: s.edit ? s.base : server }));
    },
    revert: (part) => {
      setError(null);
      setState((s) => {
        if (!s.edit) return s;
        const next = { ...s.edit, [part]: server[part] };
        return !busy && sameBotDraft(next, server) ? NO_EDIT : { ...s, edit: next };
      });
    },
    keepMine: () => setState((s) => ({ ...s, base: server })),
    takeNew: () => {
      setState(NO_EDIT);
      setError(null);
    },
    save: async () => {
      if (busy) return;
      setBusy(true);
      setError(null);
      try {
        const written = await save({ bot: shown.bot.trim(), bot_args: shown.args });
        if (!written) return;
        setState((s) =>
          s.edit === null || s.edit === edit ? NO_EDIT : { ...s, base: botDraftOf(written) },
        );
      } catch (e) {
        setError(refusalText(e));
      } finally {
        setBusy(false);
      }
    },
  };
}

// IssueDraftsProvider is mounted above the tabs and keyed by the issue: moving
// the panel to another issue drops both drafts.
export function IssueDraftsProvider({
  issue,
  deleted,
  save,
  children,
}: {
  issue: NativeIssue;
  deleted: boolean;
  save: Save;
  children: ReactNode;
}) {
  const description = useDescriptionState(issue, deleted, save);
  const bot = useBotState(issue, save);
  return (
    <IssueDraftsContext.Provider value={{ description, bot }}>
      {children}
    </IssueDraftsContext.Provider>
  );
}
