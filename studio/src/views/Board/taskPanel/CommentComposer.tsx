import { useId, useLayoutEffect, useRef } from "react";

import { Button } from "@/components/ui/Button";
import { Textarea } from "@/components/ui/Textarea";
import { useServerInfoStore } from "@/store/serverInfo";

import { useCommentComposer } from "./commentComposer";
import { ensureFeedMemory, usePanel } from "./panelContext";
import { slashHint } from "./slashCommand";

// The comment field under the feed, outside its scrolling (activity-tab.md,
// "Поле комментария"): `Ctrl`/`⌘`+`Enter` or "Send" posts the text as typed,
// an empty or blank text is not sent, the field and the button are locked
// while the request runs. The draft is kept per issue in the page's memory
// (commentComposer.ts); `Esc` is not handled here — it reaches the panel,
// which closes, and the text stays a draft. The request, the answer rule and
// the refusal table belong to the frame (`sendComment`).

// The field grows from 3 lines to 10, then scrolls.
const MAX_FIELD_HEIGHT = "calc(10 * 1.25rem + 0.75rem + 2px)";

export function CommentComposer() {
  const { issue, deleted, sendComment, feedMemory } = usePanel();
  const { draft, sending, error, setDraft } = useCommentComposer(issue.id);
  const mode = useServerInfoStore((s) => s.info?.mode);
  const fieldRef = useRef<HTMLTextAreaElement | null>(null);
  const uid = useId();
  const hintId = `${uid}-hint`;
  const errorId = `${uid}-error`;

  const hint = slashHint(draft, mode);
  const blank = draft.trim() === "";
  const locked = deleted || sending;

  // Grow with the text (the CSS maximum stops it at 10 lines).
  useLayoutEffect(() => {
    const el = fieldRef.current;
    if (!el) return;
    el.style.height = "auto";
    el.style.height = `${el.scrollHeight}px`;
  }, [draft]);

  const submit = () => {
    if (blank || locked) return;
    // An own comment always takes the feed to its end.
    ensureFeedMemory(feedMemory, issue.id).pinned = true;
    void sendComment(draft);
  };

  const describedBy = [hintId, error ? errorId : ""].filter(Boolean).join(" ");

  return (
    <div className="shrink-0 border-t border-border-default px-4 py-3" data-comment-composer>
      <label htmlFor={`${uid}-field`} className="mb-1 block text-xs font-medium text-fg-muted">
        Comment
      </label>
      <Textarea
        ref={fieldRef}
        id={`${uid}-field`}
        rows={3}
        value={draft}
        readOnly={sending}
        disabled={deleted}
        error={!!error}
        aria-describedby={describedBy}
        style={{ maxHeight: MAX_FIELD_HEIGHT }}
        className="resize-none overflow-y-auto"
        onChange={(e) => setDraft(e.target.value)}
        onKeyDown={(e) => {
          if (e.key !== "Enter" || !(e.ctrlKey || e.metaKey)) return;
          if (e.nativeEvent.isComposing) return;
          e.preventDefault();
          submit();
        }}
      />
      <div id={hintId} role="status" className="mt-1 min-h-4 text-xs text-fg-subtle">
        {hint}
      </div>
      {error && (
        <p id={errorId} role="alert" className="mt-1 text-xs text-danger-fg">
          {error}
        </p>
      )}
      <div className="mt-2 flex items-center justify-between gap-2">
        <span className="text-xs text-fg-subtle">Ctrl/⌘+Enter to send</span>
        <Button
          type="button"
          variant="primary"
          size="sm"
          disabled={blank || locked}
          onClick={submit}
        >
          {sending ? "Sending…" : "Send"}
        </Button>
      </div>
    </div>
  );
}
