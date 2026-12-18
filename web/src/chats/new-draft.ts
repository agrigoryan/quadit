// What is written for a new chat, kept in this browser per project (its
// text, and the agent picked for it) so that it survives leaving the page;
// cleared once the chat starts. Files are not kept: they are uploaded with
// the page.

import { keep, readKept } from "@/lib/kept";

const DRAFTS = "quadit.chat.new";

export interface NewChatDraft {
  text: string;
  /** The agent picked for it; none until one is picked. */
  agentId?: string;
}

const all = () => readKept<Record<string, NewChatDraft>>(DRAFTS, {});

export const readNewDraft = (projectId: string): NewChatDraft => all()[projectId] ?? { text: "" };

export function keepNewDraft(projectId: string, draft: NewChatDraft) {
  const drafts = all();
  if (!draft.text && !draft.agentId) delete drafts[projectId];
  else drafts[projectId] = draft;
  keep(DRAFTS, drafts);
}

export function clearNewDraft(projectId: string) {
  const drafts = all();
  delete drafts[projectId];
  keep(DRAFTS, drafts);
}
