// Which folders a project's admin may point its source at (workspace agents
// design, "A project's folder"): an install admin any; any other admin only
// inside the folders the install's admin gave the workspace, none when it
// gave none. The server judges every path (by components, case-folded where
// the system folds, and again on the canonical path the machine finds);
// the page only says the rule and the server's refusal in words.

import { useSession } from "@/auth/session";
import { ApiError } from "@/data/api";
import { t } from "@/lib/i18n";
import { useWorkspaceAgents } from "@/settings/agents/workspace-agents";

/** The folders the person may use: null for any (an install admin, or a server before the workspace agents). */
export function useFolderRoots(): string[] | null {
  const installAdmin = useSession((s) => !!s.user?.is_admin);
  const row = useWorkspaceAgents();
  if (installAdmin || !row) return null;
  return row.roots ?? [];
}

/** The folder field's hint under the rule: which folders may be used, or that only an install admin sets it. */
export function rootsHint(roots: string[] | null): string | null {
  if (roots === null) return null;
  if (roots.length === 0) return t("source.rootsNone");
  return t("source.rootsHint", { roots: roots.join(", ") });
}

/** The words for an `outside_roots` refusal; null for any other. */
export function outsideRootsWords(err: unknown, roots: string[] | null): string | null {
  if (!(err instanceof ApiError) || err.code !== "outside_roots") return null;
  if (roots && roots.length > 0) return t("source.outside_roots", { roots: roots.join(", ") });
  if (roots) return t("source.rootsNone");
  return err.message;
}
