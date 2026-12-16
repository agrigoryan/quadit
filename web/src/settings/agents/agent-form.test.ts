// runOf (settings/agents/agent-form.tsx): what is sent of how an agent
// runs. A new agent needs a program; a saved one sends only what changed,
// and an agent from before programs is edited without choosing one until
// something of how it runs changes. Instructions go as typed.

import { describe, expect, it } from "vitest";
import { type AgentDraft, draftOf, runOf } from "@/settings/agents/agent-form";
import type { AgentMember } from "@/settings/agents/data";

const old = { user_id: "a1", name: "Old", handle: "old", kind: "agent", role: "member" } as AgentMember;
const coder = { ...old, name: "Coder", handle: "coder", program: "claude", model: "opus" } as AgentMember;

describe("runOf", () => {
  it("needs a program for a new agent, and sends every field of it", () => {
    expect(runOf(draftOf(undefined))).toMatchObject({ bad: "program" });
    expect(runOf({ ...draftOf(undefined), program: "codex", instructions: "  Be brief.\n" })).toEqual({
      program: "codex",
      model: "",
      effort: "",
      instructions: "  Be brief.\n",
    });
  });

  it("lets an agent from before programs be renamed without one, and asks for one once how it runs changes", () => {
    const before = draftOf(old, "");
    expect(runOf({ ...before, name: "Renamed" }, before)).toEqual({});
    expect(runOf({ ...before, model: "opus" }, before)).toMatchObject({ bad: "program" });
    expect(runOf({ ...before, program: "claude", model: "opus" }, before)).toEqual({
      program: "claude",
      model: "opus",
    });
  });

  it("sends only the run fields changed since saved, instructions as typed", () => {
    const before: AgentDraft = draftOf(coder, "Write tests.");
    expect(runOf({ ...before, description: "x" }, before)).toEqual({});
    expect(runOf({ ...before, effort: "high" }, before)).toEqual({ effort: "high" });
    expect(runOf({ ...before, instructions: "\t- one\n  - two\n" }, before)).toEqual({
      instructions: "\t- one\n  - two\n",
    });
    expect(runOf({ ...before, model: " opus " }, before)).toEqual({});
  });
});
