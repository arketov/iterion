import { useId, useLayoutEffect, useRef, useState } from "react";

import type { IssueComment } from "@/api/native";
import MarkdownText from "@/components/Runs/conversation/MarkdownText";
import { Badge } from "@/components/ui/Badge";

import { useFeedFlag } from "./feedState";
import { FeedTime } from "./FeedTime";

// A comment is folded above this many lines of text, by height (FT-17).
const FOLD_LINES = 15;
const FALLBACK_LINE_PX = 18;

function lineHeightOf(el: HTMLElement): number {
  const probe = (el.firstElementChild as HTMLElement | null) ?? el;
  const lh = parseFloat(window.getComputedStyle(probe).lineHeight);
  return Number.isFinite(lh) && lh > 0 ? lh : FALLBACK_LINE_PX;
}

// CommentEntry: author, time and the text of a comment (activity-tab.md,
// "Комментарий в ленте"). The text is Markdown without HTML (the shared
// renderer, "comment" variant); a body taller than 15 lines is folded with a
// "Show more" toggle. An iterion auto-comment is told by its episode key, never
// by the author's name.
export function CommentEntry({ comment, time }: { comment: IssueComment; time: string | null }) {
  const auto = !!comment.episode;
  const author = auto ? "iterion" : comment.author?.trim() || "Unknown";
  const [open, setOpen] = useFeedFlag(`comment:${comment.id}`);
  const bodyId = useId();
  const bodyRef = useRef<HTMLDivElement | null>(null);
  const [fold, setFold] = useState<{ tall: boolean; limit: number }>({ tall: false, limit: 0 });

  // Measured, not guessed from the text length: the panel's width changes how
  // many lines a body takes, and a body that fits has no toggle.
  useLayoutEffect(() => {
    const el = bodyRef.current;
    if (!el) return;
    const measure = () => {
      const limit = lineHeightOf(el) * FOLD_LINES;
      const tall = el.scrollHeight > limit + 1;
      setFold((cur) => (cur.tall === tall && cur.limit === limit ? cur : { tall, limit }));
    };
    measure();
    if (typeof ResizeObserver === "undefined") return;
    const ro = new ResizeObserver(measure);
    ro.observe(el);
    return () => ro.disconnect();
  }, [comment.body]);

  const folded = fold.tall && !open;
  return (
    <div
      className={`min-w-0 rounded-md border px-2.5 py-2 ${
        auto ? "border-border-default bg-surface-2" : "border-border-default bg-surface-1"
      }`}
      data-comment={comment.id}
      data-auto={auto ? "true" : undefined}
    >
      <div className="mb-1 flex flex-wrap items-baseline gap-x-2 gap-y-0.5 text-xs">
        <span className="font-medium text-fg-default">{author}</span>
        {auto && <Badge variant="neutral">Automatic</Badge>}
        <FeedTime iso={time} />
      </div>
      <div
        ref={bodyRef}
        id={bodyId}
        className="min-w-0"
        style={folded ? { maxHeight: fold.limit, overflow: "hidden" } : undefined}
      >
        <MarkdownText value={comment.body} size="sm" variant="comment" />
      </div>
      {fold.tall && (
        <button
          type="button"
          aria-expanded={open}
          aria-controls={bodyId}
          onClick={() => setOpen(!open)}
          className="mt-1 text-micro text-accent-text underline underline-offset-2 hover:decoration-2"
        >
          {open ? "Show less" : "Show more"}
        </button>
      )}
    </div>
  );
}
