import { formatDateTime } from "@/lib/format";

// The time of an entry: a `time` element with the RFC 3339 value as its
// attribute and its tooltip, shown in the local zone (screens' general rule).
// An entry without a time shows none.
export function FeedTime({ iso }: { iso: string | null }) {
  if (!iso) return null;
  return (
    <time
      dateTime={iso}
      title={iso}
      className="ml-auto whitespace-nowrap text-micro text-fg-subtle"
    >
      {formatDateTime(iso)}
    </time>
  );
}
