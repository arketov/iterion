// The path a run console hands to the editor.
//
// The server records a run's workflow file as an absolute path. The open route
// names a file under the project folder by its path relative to that folder,
// so the console makes the same reduction before it navigates: the editor tab
// and the address then carry the name the route would answer with, `node` and
// `from` stay in the address, and a second jump finds the tab again.

import { relativeToProjectRoot } from "@/lib/openByPath";

/** runFileEditorPath returns the run's file path relative to the project
 *  folder (workDir) in slash form when it lies under it, compared the way
 *  Open… compares a typed path. A path outside the folder, a relative path,
 *  or one with no workDir to compare with is returned unchanged. */
export function runFileEditorPath(filePath: string, workDir?: string | null): string {
  if (!workDir) return filePath;
  const slashed = filePath.replace(/\\/g, "/");
  if (!(slashed.startsWith("/") || /^[A-Za-z]:\//.test(slashed))) return filePath;
  return relativeToProjectRoot(slashed, workDir) ?? filePath;
}

/** runFileEditorUrl builds the /editor address for a run's file: `file` is the
 *  reduced path, `from` the run and `node` the optional node. */
export function runFileEditorUrl(
  filePath: string,
  workDir: string | null | undefined,
  runId: string,
  nodeId?: string,
): string {
  const file = encodeURIComponent(runFileEditorPath(filePath, workDir));
  const node = nodeId ? `&node=${encodeURIComponent(nodeId)}` : "";
  return `/editor?file=${file}${node}&from=${encodeURIComponent(runId)}`;
}
