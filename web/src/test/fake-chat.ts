// A chat's row for the tests: a project's main chat, unless told otherwise.

import type { Chat } from "@/types/chats";

export const fakeChat = (over: Partial<Chat> = {}): Chat => ({
  id: "c1",
  thread_id: "th-c1",
  key: "C-1",
  number: 1,
  project_id: "p1",
  main: true,
  agent_id: "a1",
  created_at: 1,
  created_seq: 1,
  updated_seq: 1,
  activity_seq: 1,
  ...over,
});
