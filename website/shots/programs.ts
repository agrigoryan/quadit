// What the demo's agents say and do, each in the output of the program it
// is named after, as the server's reader of that program takes it
// (internal/runner/agent): Claude Code's stream-json, the app server's
// notifications of Codex, the Agent Client Protocol of Antigravity. The
// program that plays it is the stand-in (web/e2e/standin.ts).

import { claude, moved, planned, type Step } from "../../web/e2e/standin.ts";

export type Status = "in_progress" | "completed";

/** A program's way to say what an agent does: each gives the steps of a script. */
export interface Voice {
  /** The session begins. */
  init: Step[];
  says(text: string): Step[];
  /** A command the agent ran, what it was for (shown where the program tells it), and what it printed. */
  ran(command: string, description: string, output?: string): Step[];
  /** A file the agent changed: the lines taken out and put in. */
  edited(path: string, at: number, before: string[], after: string[]): Step[];
  /** The agent's plan, with where each step of it is. */
  plan(steps: string[], states: (Status | "pending")[]): Step[];
  /** The work's end, with the agent's reply. */
  done(reply: string): Step[];
}

let calls = 0;
const next = (what: string) => `${what}-${++calls}`;
const line = (value: unknown): Step => ({ out: JSON.stringify(value) });
const hunk = (before: string[], after: string[]) => [...before.map((l) => `-${l}`), ...after.map((l) => `+${l}`)];

export const claudeCode: Voice = {
  // No model is named, as the stand-in is none.
  init: [claude.init("")],
  says: (text) => [claude.text(next("said"), text)],
  ran(command, description, output = "") {
    const id = next("ran");
    return [
      claude.call(id, "Bash", `tool-${id}`, { command, description }),
      claude.result(`tool-${id}`, output, { stdout: output, stderr: "", interrupted: false }),
    ];
  },
  edited(path, at, before, after) {
    const id = next("edit");
    return [
      claude.call(id, "Edit", `tool-${id}`, { file_path: `{folder}/${path}`, old_string: before.join("\n"), new_string: after.join("\n") }),
      claude.result(`tool-${id}`, `The file ${path} has been updated.`, {
        filePath: path,
        structuredPatch: [{ oldStart: at, oldLines: before.length, newStart: at, newLines: after.length, lines: hunk(before, after) }],
      }),
    ];
  },
  plan: (steps, states) => [
    ...planned(steps),
    ...states.flatMap((state, i) => (state === "pending" ? [] : moved(i + 1, state, next("plan")))),
  ],
  done: (reply) => claude.done(reply),
};

/** A notification of Codex's app server; the server opened the thread and began the turn by itself. */
const codexSays = (method: string, params: object) => line({ method, params: { threadId: "{session}", turnId: "turn-1", ...params } });
const codexItem = (item: { id: string; type: string } & Record<string, unknown>, begun: Record<string, unknown> = {}) => [
  codexSays("item/started", { item: { ...item, status: "inProgress", ...begun } }),
  codexSays("item/completed", { item: { ...item, status: "completed" } }),
];

export const codex: Voice = {
  init: [],
  says: (text) => [codexSays("item/completed", { item: { id: next("msg"), type: "agentMessage", phase: "commentary", text } })],
  ran: (command, _, output = "") =>
    codexItem({ id: next("ran"), type: "commandExecution", command, aggregatedOutput: output, exitCode: 0 }, { aggregatedOutput: null, exitCode: null }),
  edited: (path, at, before, after) =>
    codexItem({
      id: next("edit"),
      type: "fileChange",
      changes: [
        {
          path: `{folder}/${path}`,
          kind: { type: "update" },
          diff: [`@@ -${at},${before.length} +${at},${after.length} @@`, ...hunk(before, after), ""].join("\n"),
        },
      ],
    }),
  plan: (steps, states) => [
    codexSays("turn/plan/updated", { plan: steps.map((step, i) => ({ step, status: states[i] === "in_progress" ? "inProgress" : states[i] })) }),
  ],
  done: (reply) => [
    codexSays("item/completed", { item: { id: next("msg"), type: "agentMessage", phase: "final_answer", text: reply } }),
    codexSays("turn/completed", { turn: { id: "turn-1", status: "completed" } }),
    { exit: 0 },
  ],
};

/** An update of Antigravity's session. */
const agySays = (update: { sessionUpdate: string } & Record<string, unknown>) =>
  line({ jsonrpc: "2.0", method: "session/update", params: { sessionId: "{session}", update } });
const agyTool = (name: string, rawInput: object, ended: object) => {
  const call = { name, toolCallId: next("call"), rawInput };
  return [
    agySays({ sessionUpdate: "tool_call", status: "in_progress", ...call }),
    agySays({ sessionUpdate: "tool_call_update", status: "completed", ...call, ...ended }),
  ];
};
const agyWords = (text: string) => agySays({ sessionUpdate: "agent_message_chunk", messageId: next("step"), content: { type: "text", text } });

export const antigravity: Voice = {
  init: [],
  // Words end once the model's call does, which its use of tokens says.
  says: (text) => [agyWords(text), agySays({ sessionUpdate: "usage_update", _meta: { antigravity: { turnUsage: {} } } })],
  ran: (command, _, output = "") =>
    agyTool(
      "run_command",
      { CommandLine: command },
      { rawOutput: { exit_code: 0, output: `Command exited with code 0.\n\n${output ? `Command output:\n${output}` : "No output from the command."}` } },
    ),
  edited: (path, _, before, after) =>
    agyTool(
      "edit_file",
      { Path: `{folder}/${path}`, Target: before.join("\n"), Replacement: after.join("\n") },
      { rawOutput: {}, content: [{ type: "diff", path: `{folder}/${path}`, oldText: before.join("\n"), newText: after.join("\n") }] },
    ),
  plan: (steps, states) =>
    agyTool("update_steps", { steps: steps.map((title, i) => ({ title, status: states[i] === "completed" ? "done" : states[i] })) }, {}),
  done: (reply) => [
    agyWords(reply),
    // {prompt} is the number of the prompt it answers.
    { out: `{"jsonrpc":"2.0","id":{prompt},"result":{"stopReason":"end_turn"}}` },
    { exit: 0 },
  ],
};
