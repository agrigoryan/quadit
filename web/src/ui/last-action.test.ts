// What a member last did (ui/last-action.ts), as the server records it
// ("comment.create SVA-63"), in words: never the change's own name.

import { describe, expect, it } from "vitest";
import { lastActionWords } from "@/ui/last-action";

describe("a member's last action in words", () => {
  it("names the task a change on a task was on", () => {
    expect(lastActionWords("comment.create SVA-63")).toBe("commented on SVA-63");
    expect(lastActionWords("task.take GS-2")).toBe("took GS-2");
    expect(lastActionWords("decision.open SVA-7")).toBe("asked a question on SVA-7");
  });

  it("says what was done when the change names no task", () => {
    expect(lastActionWords("session.update")).toBe("updated a run");
    expect(lastActionWords("doc.edit")).toBe("edited a page");
    // A comment on a page carries no task's key.
    expect(lastActionWords("comment.create")).toBe("commented");
  });

  it("leaves out a key that is not a task's", () => {
    // A claim's key is its state; a project's is its key.
    expect(lastActionWords("resource.acquire holding")).toBe("took a shared resource");
    expect(lastActionWords("project.create SVA")).toBe("created a project");
  });

  it("says nothing for a change it has no words for, rather than its name", () => {
    expect(lastActionWords("gizmo.frob SVA-1")).toBe("");
    expect(lastActionWords("")).toBe("");
    expect(lastActionWords(undefined)).toBe("");
  });
});
