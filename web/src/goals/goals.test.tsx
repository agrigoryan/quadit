// @vitest-environment jsdom
// Goals (goals/): the card that puts one to a person, with the review
// checkbox and Ask for changes; its promises on the epic's page, how far
// each is, and a new check; and the report under the agent's words.

import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { MemoryRouter } from "react-router";
import { afterEach, beforeEach, expect, it } from "vitest";
import { clearStore, loadBootstrap } from "@/data/store";
import { DecisionBlock } from "@/decisions/decision-block";
import { GoalReport } from "@/goals/goal-report";
import { GoalSection } from "@/goals/goal-section";
import { fakeChat } from "@/test/fake-chat";
import { type FakeServer, fakeServer } from "@/test/fake-server";
import { WithQuery } from "@/test/query";
import type { Decision, Member, ProjectSettings, Task, User, Workspace } from "@/types/core";
import type { Epic } from "@/types/plan";
import { TooltipProvider } from "@/ui/tooltip";

const CHANGES = "/api/v1/w/acme/changes?events=1";
const GOAL = "/api/v1/w/acme/epics/e1/goal";
const ann = { user_id: "u1", role: "admin", name: "Ann", kind: "person", handle: "ann" } as Member;
const ada = { user_id: "a1", role: "member", name: "Ada", kind: "agent", handle: "ada" } as Member;
const promises = [
  { n: 1, text: "The train moves", proof: "Tryout, with video" },
  { n: 3, text: "Old saves open", proof: "Test" },
];
const epic = { id: "e1", thread_id: "the", project_id: "p1", name: "Train level", state: "active", rank: "a" } as Epic;
const decision = {
  id: "d1",
  thread_id: "thc",
  kind: "approval",
  question: "Approve the goal “Train level”?",
  details: "- P1: The train moves",
  state: "open",
  action: "goal.agree",
  action_args: { epic: "e1", promises, left_out: "Music" },
  asked_id: "u1",
  created_by: "a1",
  created_at: Date.now(),
  updated_at: Date.now(),
  updated_seq: 1,
  rank: "a",
} as Decision;
const check = { id: "t9", thread_id: "th9", key: "SVA-9", project_id: "p1", status_id: "s1", title: "Check" } as Task;
let server: FakeServer;

beforeEach(() => {
  server = fakeServer();
});
afterEach(() => cleanup());

function show(what: React.ReactNode, goal: Epic["goal"], settings: ProjectSettings = {}) {
  clearStore();
  loadBootstrap("acme", {
    seq: 1,
    me: ann,
    user: { id: "u1" } as User,
    workspace: { id: "w", slug: "acme", name: "Acme" } as Workspace,
    projects: [{ id: "p1", key: "SVA", name: "Game", rank: "a", settings }],
    members: [ann, ada],
    tasks: [check],
    chats: [fakeChat({ thread_id: "thc" })],
    decisions: [decision],
    epics: [{ ...epic, goal }],
  });
  return render(
    <WithQuery>
      <MemoryRouter>
        <TooltipProvider>{what}</TooltipProvider>
      </MemoryRouter>
    </WithQuery>,
  );
}

/** The changes sent. */
function changes() {
  const sent: unknown[] = [];
  server.post(CHANGES, (body: { changes: unknown[] }) => {
    sent.push(...body.changes);
    return { results: [{}] };
  });
  return sent;
}

const asked = { asked: { promises, decision_id: "d1" } };

it("puts a goal to its person as promises with their proof, never as the change's arguments", () => {
  show(<DecisionBlock decision={decision} />, asked);
  const list = within(screen.getByRole("list", { name: "Promises" }));
  expect(list.getAllByRole("listitem").map((li) => li.textContent)).toEqual([
    "1The train movesTryout, with video",
    "3Old saves openTest",
  ]);
  expect(screen.getByText("Music")).toBeInTheDocument();
  expect(screen.queryByText(/goal\.agree/)).toBeNull();
});

it("approves it, saying how its changes are reviewed only once the person said so", async () => {
  const sent = changes();
  show(<DecisionBlock decision={decision} />, asked, { review: "every" });
  const box = screen.getByRole("checkbox", { name: "Review each change before merging" });
  expect(box).toBeChecked();
  fireEvent.click(box);
  fireEvent.click(screen.getByRole("button", { name: "Approve" }));
  await waitFor(() =>
    expect(sent).toMatchObject([{ type: "decision.pick", args: { id: "d1", outcome: "approved", review: "no" } }]),
  );
});

it("asks for changes only with words", async () => {
  const sent = changes();
  show(<DecisionBlock decision={decision} />, asked);
  fireEvent.click(screen.getByRole("button", { name: "Ask for changes" }));
  const dialog = within(await screen.findByRole("dialog"));
  fireEvent.click(dialog.getByRole("button", { name: "Ask for changes" }));
  expect(await dialog.findByText("Say what should change")).toBeInTheDocument();
  fireEvent.change(dialog.getByRole("textbox"), { target: { value: "Add a boss" } });
  fireEvent.click(dialog.getByRole("button", { name: "Ask for changes" }));
  await waitFor(() =>
    expect(sent).toMatchObject([
      { type: "decision.pick", args: { id: "d1", outcome: "declined", note: "Add a boss" } },
    ]),
  );
});

const agreed = { promises, agreed_by: "u1", agreed_at: Date.now(), check: { task_id: "t9", round: 1, at: 1 } };
const found = {
  agreed_at: 1,
  check: "SVA-9",
  promises: [
    { ...promises[0], state: "proven", tasks: ["SVA-9"], note: "Rode it" },
    { ...promises[1], state: "broken", note: "An old save crashes" },
  ],
};

it("says on the epic's page how far each promise is, and checks them again when asked", async () => {
  server.get(GOAL, { goal: found });
  const sent = changes();
  show(<GoalSection epic={{ ...epic, goal: agreed }} tasks={[]} readOnly={false} />, agreed);
  expect(await screen.findByText(/^1 of 2 proven · approved by you/)).toBeInTheDocument();
  expect(screen.getByText("Broken")).toBeInTheDocument();
  expect(screen.getByRole("link", { name: "SVA-9" })).toBeInTheDocument();
  fireEvent.click(screen.getByRole("button", { name: "Check again" }));
  await waitFor(() => expect(sent).toMatchObject([{ type: "goal.check", args: { epic: "e1" } }]));
});

it("reports the last check in the chat, and nothing for an earlier one", async () => {
  server.get(GOAL, { goal: found });
  show(<GoalReport epicId="e1" taskId="t9" />, agreed);
  const card = within(await screen.findByRole("region", { name: "Train level" }));
  expect(card.getByText("1 of 2 proven")).toBeInTheDocument();
  expect(card.getByText("An old save crashes")).toBeInTheDocument();
  cleanup();
  // What broke is being fixed: the report stays what the check found.
  const last = { state: "broken", note: "An old save crashes" };
  server.get(GOAL, { goal: { ...found, promises: [found.promises[0], { ...promises[1], state: "building", last }] } });
  show(<GoalReport epicId="e1" taskId="t9" />, agreed);
  expect(await screen.findByText("An old save crashes")).toBeInTheDocument();
  expect(screen.getByText("Broken")).toBeInTheDocument();
  cleanup();
  const { container } = show(<GoalReport epicId="e1" taskId="t8" />, agreed);
  expect(container).toBeEmptyDOMElement();
});
