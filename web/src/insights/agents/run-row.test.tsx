// @vitest-environment jsdom
// A run's line (insights/agents/run-row.tsx) and the task's list of them
// (insights/task-work.tsx): the state first, in words, and what started it;
// why a queued run waits, which computer starts it, why one did not start
// or failed and what to do; Stop for whoever may change the task while the
// run is open; a run done that waits for the answer to the question its
// agent asked since; and, opened, what it did, in words, never as JSON.

import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { MemoryRouter } from "react-router";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { api } from "@/data/api";
import { clearOutbox } from "@/data/mutate";
import { queryClient } from "@/data/query";
import { clearStore, loadBootstrap } from "@/data/store";
import { taskKeys } from "@/data/task-detail";
import { RunRow } from "@/insights/agents/run-row";
import { TaskWork } from "@/insights/task-work";
import { WithQuery } from "@/test/query";
import type { Decision, Member, Task, User, Workspace } from "@/types/core";
import type { Run, RunState, WaitsFor } from "@/types/runs";
import { TooltipProvider } from "@/ui/tooltip";

const now = Date.UTC(2026, 10, 24, 12, 0);

const ann = { user_id: "u1", handle: "ann", name: "Ann", kind: "person", role: "owner" } as Member;
const bea = { user_id: "u2", handle: "bea", name: "Bea", kind: "person", role: "member" } as Member;
const claude = {
  user_id: "a1",
  handle: "claude",
  name: "Claude",
  kind: "agent",
  role: "member",
  program: "claude",
} as Member;
const task = { id: "t1", key: "SVA-12", project_id: "p1", status_id: "s1", title: "Boss fight" } as Task;

/** The store as `me` sees it (Ann by default, the owner). */
function load(me: Member = ann, more: { runs?: Run[]; decisions?: Decision[]; tasks?: Task[] } = {}) {
  cleanup();
  clearStore();
  loadBootstrap("acme", {
    seq: 1,
    me,
    user: { id: me.user_id } as User,
    workspace: { id: "w", slug: "acme" } as Workspace,
    projects: [
      { id: "p1", key: "SVA", name: "Game", rank: "a" },
      { id: "p2", key: "GS", name: "Other", rank: "b" },
    ],
    members: [ann, bea, claude],
    tasks: more.tasks ?? [task],
    runs: more.runs ?? [],
    decisions: more.decisions ?? [],
  });
}

/** A run of @claude on SVA-12 that Ann asked for by assigning it, taken by Aram's MacBook Pro once it was claimed. */
const run = (state: RunState, over: Partial<Run> = {}): Run => ({
  id: "r1",
  conversation_id: "c1",
  agent_id: "a1",
  task_id: "t1",
  project_id: "p1",
  state,
  reason: "",
  cause_type: "assigned",
  by_agent: false,
  asked_by: "u1",
  generation: 1,
  attempt: 1,
  changes: 0,
  requested_at: now - 5 * 60_000,
  updated_seq: 1,
  ...(state === "requested"
    ? {}
    : {
        program: "claude",
        machine_name: "Aram's MacBook Pro",
        claimed_at: now - 4 * 60_000,
      }),
  ...(state === "running" || state === "done" ? { accepted_at: now - 3 * 60_000 } : {}),
  ...(state === "requested" || state === "claimed" || state === "running" ? {} : { ended_at: now - 60_000 }),
  ...over,
});

function wrap(children: React.ReactNode) {
  render(
    <MemoryRouter>
      <WithQuery>
        <TooltipProvider>{children}</TooltipProvider>
      </WithQuery>
    </MemoryRouter>,
  );
}

function show(shown: Run, waits?: WaitsFor) {
  wrap(
    <ul>
      <RunRow run={shown} now={now} waits={waits} />
    </ul>,
  );
}

const expand = () => fireEvent.click(screen.getByRole("button", { name: /^Show the run/ }));

beforeEach(() => load());

afterEach(async () => {
  await clearOutbox();
  vi.restoreAllMocks();
});

describe("a run's line", () => {
  it.each([
    ["requested", "Queued"],
    ["claimed", "Starting"],
    ["running", "Working"],
    ["done", "Done"],
    ["failed", "Failed"],
    ["stopped", "Stopped"],
    ["not_started", "Not started"],
  ] as const)("shows a %s run as %s", (state, word) => {
    show(run(state));
    expect(screen.getByText(word)).toBeInTheDocument();
  });

  it("says what started it and who: a person by name, an agent's words as an agent's", () => {
    show(run("done"));
    expect(screen.getByRole("button", { name: "Show the run: Ann assigned it" })).toBeInTheDocument();
    show(run("done", { cause_type: "comment", by_agent: true }));
    expect(screen.getByRole("button", { name: "Show the run: An agent commented" })).toBeInTheDocument();
    show(run("requested", { cause_type: "assigned", continues_run: "r0" }));
    expect(screen.getByRole("button", { name: "Show the run: Goes on where it stopped" })).toBeInTheDocument();
  });

  it("says since when a queued run waits, and how long a working one has worked since its program took the prompt", () => {
    show(run("requested"));
    expect(screen.getByText("queued 5m")).toBeInTheDocument();
    show(run("running", { accepted_at: now - 3 * 60_000 }));
    expect(screen.getByText("for 3m")).toBeInTheDocument();
    show(run("running", { accepted_at: now - 20_000 }));
    expect(screen.getByText("for under a minute")).toBeInTheDocument();
  });

  it("names the computer that took it, and which computer starts it while it starts", () => {
    show(run("claimed"));
    expect(screen.getByText("Aram's MacBook Pro")).toBeInTheDocument();
    expect(screen.getByText("Starting Claude Code on Aram's MacBook Pro.")).toBeInTheDocument();
  });
});

describe("why a queued run waits", () => {
  it.each([
    [{ reason: "", computer: "Studio" }, "It can start on Studio."],
    [
      { reason: "no_computer" },
      "You have no computer set up to run agents. On yours, run quadit runner add SVA FOLDER, then quadit runner serve.",
    ],
    [
      { reason: "no_folder" },
      "None of your computers has a folder for this project. On one of them, run quadit runner add SVA FOLDER.",
    ],
    [{ reason: "offline", computer: "Studio" }, "Studio is offline."],
    [
      { reason: "offline", computer: "Studio", offline: [{ name: "Studio", seen_at: now - 2 * 3_600_000 }] },
      "Studio is offline, last seen 2h.",
    ],
    [
      {
        reason: "offline",
        computer: "Studio",
        offline: [{ name: "Studio", seen_at: now - 2 * 3_600_000 }, { name: "Den" }],
      },
      "Studio (last seen 2h) and Den are offline.",
    ],
    [{ reason: "agent_off" }, "@claude is suspended or no longer in the workspace, so nothing starts it."],
    [{ reason: "no_program" }, "@claude has no program chosen. An admin chooses one in its settings."],
    [
      { reason: "no_longer_asked" },
      "Nothing asks @claude for it any more, or the person it is for may no longer give it work here. It ends without starting.",
    ],
    [{ reason: "paused", computer: "Studio" }, "Studio is paused."],
    [{ reason: "folder_busy", computer: "Studio" }, "Another run is working in its folder on Studio."],
    [{ reason: "not_installed", computer: "Studio" }, "Claude Code isn't installed on Studio."],
    [{ reason: "not_signed_in", computer: "Studio" }, "Claude Code is not signed in on Studio."],
    [{ reason: "busy", computer: "Studio" }, "Studio is running as many agents as it takes at once."],
  ] as const)("%o: %s", (waits, line) => {
    show(run("requested"), waits);
    expect(screen.getByText(line)).toBeInTheDocument();
  });

  it("says until when a held account waits", () => {
    show(run("requested"), { reason: "account_held", computer: "Studio", until: now + 3_600_000 });
    expect(screen.getByText(/^Claude Code on Studio is held until .+, after a usage limit\.$/)).toBeInTheDocument();
  });

  it("names the person a run is for when that is someone else, and leads me to my computers when the fix is mine", () => {
    show(run("requested", { asked_by: "u2" }), { reason: "no_computer" });
    expect(screen.getByText("Bea has no computer set up to run agents.")).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Your computers" })).toBeNull();
    show(run("requested"), { reason: "no_computer" });
    expect(screen.getByRole("link", { name: "Your computers" })).toHaveAttribute("href", "/acme/settings/computers");
  });

  it("says nothing for a reason it has no words for", () => {
    show(run("requested"), { reason: "something_new" } as unknown as WaitsFor);
    expect(screen.queryByText(/something_new/)).toBeNull();
  });
});

describe("why a run did not start or failed", () => {
  it.each([
    [
      "no_program",
      "not_started",
      "Not started: @claude has no program chosen.",
      "An admin chooses one in the agent's settings.",
    ],
    [
      "no_progress",
      "not_started",
      "Not started: its last two runs on this task changed nothing.",
      "Write to @claude here to start it.",
    ],
    [
      "start_failed",
      "failed",
      "Failed: Claude Code did not start on Aram's MacBook Pro.",
      "Quadit on Aram's MacBook Pro says why. Write to @claude here to try again.",
    ],
    [
      "idle",
      "failed",
      "Failed: Claude Code printed nothing for too long, so it was stopped.",
      "Write to @claude here to go on.",
    ],
    [
      "interrupted",
      "failed",
      "Interrupted while @claude worked: Aram's MacBook Pro stopped, lost Quadit or was removed, or the work was no longer allowed.",
      "Write to @claude here to go on.",
    ],
    [
      "usage_limit",
      "failed",
      "Claude Code reached its usage limit on Aram's MacBook Pro.",
      "It goes on by itself once the limit resets.",
    ],
    [
      "not_signed_in",
      "failed",
      "Claude Code is not signed in on Aram's MacBook Pro.",
      "Sign in to Claude Code there, and it goes on by itself.",
    ],
  ] as const)("%s: says why and what to do, always shown", (reason, state, line, todo) => {
    show(run(state, { reason }));
    expect(screen.getByText(line)).toBeInTheDocument();
    expect(screen.getByText(todo)).toBeInTheDocument();
  });

  it("says how many times a run that did not start was tried", () => {
    show(run("failed", { reason: "start_failed", attempt: 3 }));
    expect(screen.getByText("Failed: Claude Code did not start on Aram's MacBook Pro in 3 tries.")).toBeInTheDocument();
  });

  it("says why with nothing to do when nothing asks any more", () => {
    show(run("not_started", { reason: "no_longer_asked" }));
    expect(
      screen.getByText("Not started: nothing asked @claude for it any more, or no one who may still give it work."),
    ).toBeInTheDocument();
  });

  it("says what to do after a cap whose time is not known", () => {
    show(run("not_started", { reason: "run_cap", by_agent: true }));
    expect(screen.getByText("Write to @claude here to start it now.")).toBeInTheDocument();
  });

  it("says when the hourly limit lifts after a cap", () => {
    show(run("not_started", { reason: "run_cap", by_agent: true, resets_at: now + 3_600_000 }));
    expect(screen.getByText("Not started: agents started @claude too often in the last hour.")).toBeInTheDocument();
    expect(
      screen.getByText(/^The hourly limit lifts at .+\. Write to @claude here to start it now\.$/),
    ).toBeInTheDocument();
  });

  it("names Codex by its title, and when a usage limit resets", () => {
    show(run("failed", { reason: "usage_limit", program: "codex", resets_at: now + 3_600_000 }));
    expect(screen.getByText("Codex reached its usage limit on Aram's MacBook Pro.")).toBeInTheDocument();
    expect(screen.getByText(/^It goes on by itself after .+\.$/)).toBeInTheDocument();
  });

  it("says nothing for a reason it has no words for", () => {
    // A reason a newer server sends, outside the generated list.
    show(run("failed", { reason: "something_new" as Run["reason"] }));
    expect(screen.queryByText(/something_new/)).toBeNull();
  });

  it("says who stopped a stopped run", () => {
    show(run("stopped", { stop_requested_by: "u2", stop_requested_at: now - 90_000 }));
    expect(screen.getByText("Stopped by Bea.")).toBeInTheDocument();
  });
});

describe("what a run did", () => {
  const lines = () =>
    within(screen.getByRole("heading", { name: "What it did" }).parentElement as HTMLElement)
      .getAllByRole("listitem")
      .map((li) => li.textContent);

  it("shows the agent's words, and folds the commands between them into one line each", () => {
    const words = (text: string) => ({ text, at: 1 });
    const shell = { tool: "shell", at: 1 };
    show(
      run("done", {
        program: "codex",
        steps: [words("I'll list the files under `src`."), shell, shell, words("I'll write `summary.txt`."), shell],
      }),
    );
    expand();
    expect(lines()).toEqual([
      "I'll list the files under src.",
      "Ran 2 commands",
      "I'll write summary.txt.",
      "Ran a command",
    ]);
    expect(screen.getByText("summary.txt").tagName).toBe("CODE");
  });

  it("gives a tool its plain name beside what the program said it does", () => {
    show(
      run("done", {
        steps: [
          { text: "Listing files under src.", at: 1 },
          { tool: "Bash", text: "Count lines in every file under src", at: 1 },
          { tool: "Write", text: "summary.txt", at: 1 },
          { tool: "edit", text: "update README.md", at: 1 },
        ],
      }),
    );
    expand();
    expect(lines()).toEqual([
      "Listing files under src.",
      "Count lines in every file under srcCommand",
      "summary.txtWrite",
      "update README.mdEdit",
    ]);
  });

  it("folds tool steps that say nothing by their kind, and says how many times", () => {
    const step = (tool: string) => ({ tool, at: 1 });
    show(
      run("done", {
        steps: [
          step("shell"),
          step("Bash"),
          step("web search"),
          step("web search"),
          step("Read"),
          step("quadit.task_get"),
        ],
      }),
    );
    expand();
    expect(lines()).toEqual(["Ran 2 commands", "Searched the web 2 times", "Used Read", "Used quadit.task_get"]);
  });

  it("never shows a step as JSON, and leaves out one that says nothing", () => {
    show(run("done", { steps: [{ anything: [1, 2] }, 7, { text: "Looked around" }, { tool: "Read", text: "" }] }));
    expand();
    expect(lines()).toEqual(["Looked around", "Used Read"]);
    expect(document.body.textContent).not.toContain("{");
  });

  it("shows its last message, whom it was for and on which computer", () => {
    show(run("done", { summary: "The boss is harder now." }));
    expand();
    expect(screen.getByRole("heading", { name: "Its last message" })).toBeInTheDocument();
    expect(screen.getByText("The boss is harder now.")).toBeInTheDocument();
    expect(screen.getByText("Ann")).toBeInTheDocument();
    expect(screen.getByText("Aram's MacBook Pro", { selector: "dd" })).toBeInTheDocument();
  });
});

describe("Stop", () => {
  const stopButton = () => screen.queryByRole("button", { name: "Stop @claude's run on SVA-12" });

  it.each(["requested", "claimed", "running"] as const)("asks a %s run to stop", async (state) => {
    const post = vi.spyOn(api, "post").mockResolvedValue({ results: [{}] });
    show(run(state));
    fireEvent.click(stopButton() as HTMLElement);
    await waitFor(() => expect(post).toHaveBeenCalled());
    const body = post.mock.calls[0]?.[1] as { changes: { type: string; args: unknown }[] };
    expect(body.changes.map(({ type, args }) => ({ type, args }))).toEqual([{ type: "run.stop", args: { id: "r1" } }]);
  });

  it("says Stopping… and cannot be pressed again while the stop is asked and the run is open", () => {
    show(run("running", { stop_requested_at: now - 1000, stop_requested_by: "u1" }));
    expect(screen.getByRole("button", { name: "Stopping…" })).toBeDisabled();
  });

  it("is not there on an ended run", () => {
    show(run("done"));
    expect(screen.queryByRole("button", { name: /Stop/ })).toBeNull();
  });

  it("stops a run on a task in the trash too", () => {
    load(ann, { tasks: [{ ...task, deleted_at: now - 60_000 }] });
    show(run("running"));
    expect(stopButton()).toBeInTheDocument();
  });

  it("is not there for a member who may only read the task's project", () => {
    load({ ...bea, scope: { read_only: true } });
    show(run("running"));
    expect(screen.queryByRole("button", { name: /Stop/ })).toBeNull();
  });
});

describe("the task's runs", () => {
  const question = (over: Partial<Decision> = {}): Decision => ({
    id: "d1",
    task_id: "t1",
    kind: "choice",
    question: "Bye or ciao?",
    state: "open",
    rank: "a",
    created_by: "a1",
    created_at: now - 30_000,
    updated_at: now - 30_000,
    updated_seq: 3,
    ...over,
  });
  const older = run("done", { id: "r0", cause_type: "comment", requested_at: now - 60 * 60_000 });

  function runs(shown: Run[], decisions: Decision[] = []) {
    load(ann, { runs: shown, decisions });
    wrap(<TaskWork task={task} />);
    return screen.getAllByRole("listitem").map((li) => li.textContent);
  }

  it("shows the newest run done as waiting for the answer to the question its agent asked, linking to it", () => {
    runs([older, run("done")], [question()]);
    const rows = screen.getAllByRole("listitem");
    expect(within(rows[0] as HTMLElement).getByText("Waiting for an answer")).toBeInTheDocument();
    expect(within(rows[0] as HTMLElement).getByRole("link", { name: "@claude asked: “Bye or ciao?”" })).toHaveAttribute(
      "href",
      "/acme/task/SVA-12",
    );
    expect(within(rows[1] as HTMLElement).getByText("Done")).toBeInTheDocument();
  });

  it("shows it done once the question is answered, or when it is someone else's", () => {
    runs([run("done")], [question({ state: "picked" })]);
    expect(screen.queryByText("Waiting for an answer")).toBeNull();
    runs([run("done")], [question({ created_by: "u2" })]);
    expect(screen.queryByText("Waiting for an answer")).toBeNull();
  });

  it("puts the open run first, above newer ended ones", () => {
    const rows = runs([
      run("running", { id: "r2", cause_type: "mentioned", requested_at: now - 10 * 60_000 }),
      run("not_started", { id: "r3", reason: "run_cap", by_agent: true, requested_at: now - 2 * 60_000 }),
    ]);
    expect(rows[0]).toContain("Ann mentioned it");
    expect(rows[1]).toContain("An agent assigned it");
  });

  it("says why a queued run waits, as the task was read", () => {
    load(ann, { runs: [run("requested")] });
    queryClient.setQueryData(taskKeys.detail("acme", "t1"), {
      events: [],
      mentionedIn: [],
      mentions: [],
      waitsFor: { r1: { reason: "no_computer" } },
    });
    wrap(<TaskWork task={task} />);
    expect(screen.getByText(/^You have no computer set up to run agents\./)).toBeInTheDocument();
  });
});
