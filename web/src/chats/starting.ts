// Chats being started from this page: sent, their row not come yet. The
// lists show each as "Starting" until the chat's own row arrives (then the
// row is the chat's), and the chat's page shows its first message at once
// (chats/new-chat.tsx). A refusal takes it away.

import { create } from "zustand";

export interface StartingChat {
  /** The chat's id, made here and sent with chat.create. */
  id: string;
  projectId: string;
  agentId: string;
  /** The first message, which the chat's title starts as. */
  message: string;
  /** When it was sent. */
  at: number;
  /** Its key, once the server gave it. */
  key?: string;
}

export const useStartingChats = create<{ starting: StartingChat[] }>(() => ({ starting: [] }));

export function startingChat(chat: StartingChat) {
  useStartingChats.setState((s) => ({ starting: [...s.starting.filter((c) => c.id !== chat.id), chat] }));
}

export function startedChat(id: string, key: string) {
  useStartingChats.setState((s) => ({ starting: s.starting.map((c) => (c.id === id ? { ...c, key } : c)) }));
}

/** Its own row and contents have come, or it was refused: no longer shown as starting. */
export function forgetStartingChat(id: string) {
  useStartingChats.setState((s) => ({ starting: s.starting.filter((c) => c.id !== id) }));
}

export function notStartedChat(id: string) {
  useStartingChats.setState((s) => ({ starting: s.starting.filter((c) => c.id !== id) }));
}

/** The longest title the server makes from a first message (core.ChatTitleMax), in characters. */
const TITLE_MOST = 80;

/** A chat's title as the server makes it from its first message (engine chatTitle): its first line with words, cut. */
export function titleFrom(message: string): string {
  for (const raw of message.split("\n")) {
    const line = raw.trim();
    if (!line) continue;
    // oxlint-disable-next-line typescript/no-misused-spread -- code points, as the server's runes count them
    const chars = [...line];
    return chars.length > TITLE_MOST
      ? `${chars
          .slice(0, TITLE_MOST - 1)
          .join("")
          .trim()}…`
      : line;
  }
  return "Chat";
}
