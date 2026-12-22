// The slash-command candidate of a comment: the ONE place the studio decides
// whether a text carries one. It follows the "leading line" rule of
// contracts/comments-api.md (the server's own rule, pkg/dispatcher/native):
//   1. the text is split on line breaks and every line is trimmed;
//   2. empty lines and lines starting with ">" (a quote) are skipped;
//   3. the first line left decides: it starts with "/" or it does not.
// A bare "/" is a candidate: the hint is wider than "will launch" (an unknown
// or empty command is an ordinary comment), so it says "may" and never blocks.

export function hasSlashCandidate(text: string): boolean {
  for (const raw of text.split("\n")) {
    const line = raw.trim();
    if (line === "" || line.startsWith(">")) continue;
    return line.startsWith("/");
  }
  return false;
}

export const SLASH_HINT_LOCAL = "A /command may launch a bot and move this issue to Ready";
export const SLASH_HINT_CLOUD = "In cloud mode a /command does not launch a bot";

// slashHint is the text under the comment field: nothing while the text has no
// candidate or the page's mode (`server_info.mode`) is not known yet; the
// cloud wording for "cloud"; the local wording for any other value.
export function slashHint(text: string, mode: string | undefined): string {
  if (!mode || !hasSlashCandidate(text)) return "";
  return mode === "cloud" ? SLASH_HINT_CLOUD : SLASH_HINT_LOCAL;
}
