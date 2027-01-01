// @vitest-environment jsdom
// The install admin's Agents page (admin/agents.tsx), against mocked answers
// of the routes of the runners design v3.2, 4.1: the settings saved as they
// change, where agents run and moving them here, the programs and sign-ins,
// what is held, leftover folders and the requests followed to their answers.

import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { MemoryRouter } from "react-router";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import type { AgentsAdmin } from "@/admin/agents-data";
import { AgentsPage } from "@/admin/agents";
import { type FakeServer, fakeServer, refuse } from "@/test/fake-server";
import { WithQuery } from "@/test/query";
import type { HostRequest } from "@/types/host-requests";
import { TooltipProvider } from "@/ui/tooltip";

const PATH = "/api/v1/admin/agents";
const now = Date.now();
let server: FakeServer;

const base = (over: Partial<AgentsAdmin> = {}): AgentsAdmin => ({
  enabled: true,
  can_hold: true,
  parallel: 2,
  paused: false,
  hold: {
    host_id: "aaaaaaaa-1111",
    this_host: "aaaaaaaa-1111",
    fence: 3,
    binding: 1,
    taken_at: now - 3_600_000,
    bound_at: now - 86_400_000,
    holder_here: true,
  },
  programs: [
    {
      program: "claude",
      found: true,
      version: "2.1.3",
      path: "/usr/local/bin/claude",
      sign_in_command: "/usr/local/bin/claude auth login",
      checked_at: now - 60_000,
    },
    { program: "codex", found: false, version: "", path: "", sign_in_command: "", checked_at: now - 60_000 },
  ],
  logins: [
    { account_id: "acc1", program: "claude", signed_in: true, checked_at: now - 60_000, limit_streak: 0 },
    { account_id: "acc2", program: "codex", signed_in: false, checked_at: now - 60_000, limit_streak: 0 },
  ],
  open: { runs: 0, operations: 0 },
  quarantine: [],
  requests: [],
  ...over,
});

const request = (over: Partial<HostRequest>): HostRequest => ({
  id: "q1",
  kind: "probe",
  state: "open",
  asked_at: now - 1000,
  ...over,
});

beforeAll(() => {
  // The switches measure themselves; jsdom does not.
  globalThis.ResizeObserver ??= class {
    observe() {}
    unobserve() {}
    disconnect() {}
  };
});

beforeEach(() => {
  server = fakeServer();
});

afterEach(() => vi.unstubAllGlobals());

function open(answer: AgentsAdmin = base()) {
  server.get(PATH, answer);
  server.get(`${PATH}/workspaces`, []);
  render(
    <MemoryRouter>
      <TooltipProvider>
        <AgentsPage />
      </TooltipProvider>
    </MemoryRouter>,
    { wrapper: WithQuery },
  );
}

describe("running agents", () => {
  it("saves on and off as it is flipped, and shows the answer", async () => {
    open();
    const sent: unknown[] = [];
    server.patch(PATH, (body: unknown) => {
      sent.push(body);
      return base({ enabled: false });
    });
    const on = await screen.findByRole("switch", { name: /^Run agents/ });
    expect(on).toBeChecked();
    fireEvent.click(on);
    await waitFor(() => expect(sent).toEqual([{ enabled: false }]));
    await waitFor(() => expect(screen.getByRole("switch", { name: /^Run agents/ })).not.toBeChecked());
  });

  it("checks how many at once in the browser, from 1 to 16, then saves it", async () => {
    open();
    const sent: unknown[] = [];
    server.patch(PATH, (body: unknown) => {
      sent.push(body);
      return base({ parallel: 4 });
    });
    const field = await screen.findByLabelText("Runs at once");
    fireEvent.change(field, { target: { value: "17" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText("From 1 to 16")).toBeInTheDocument();
    expect(sent).toEqual([]);
    fireEvent.change(field, { target: { value: "4" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(sent).toEqual([{ parallel: 4 }]));
  });

  it("saves whether new workspaces may run agents, and shows no switch to a server that has none", async () => {
    open(base({ new_workspaces_allowed: true }));
    const sent: unknown[] = [];
    server.patch(PATH, (body: unknown) => {
      sent.push(body);
      return base({ new_workspaces_allowed: false });
    });
    const sw = await screen.findByRole("switch", { name: /^New workspaces may run agents/ });
    expect(sw).toBeChecked();
    fireEvent.click(sw);
    await waitFor(() => expect(sent).toEqual([{ new_workspaces_allowed: false }]));
    await waitFor(() =>
      expect(screen.getByRole("switch", { name: /^New workspaces may run agents/ })).not.toBeChecked(),
    );
  });

  it("saves whether work goes on by itself after a restart", async () => {
    open(base({ continue_interrupted: true }));
    const sent: unknown[] = [];
    server.patch(PATH, (body: unknown) => {
      sent.push(body);
      return base({ continue_interrupted: false });
    });
    const sw = await screen.findByRole("switch", { name: /^Continue work after a restart/ });
    expect(sw).toBeChecked();
    fireEvent.click(sw);
    await waitFor(() => expect(sent).toEqual([{ continue_interrupted: false }]));
  });

  it("says what is under way now", async () => {
    open(base({ open: { runs: 2, operations: 1 } }));
    expect(await screen.findByText("Under way now: 2 runs, 1 merge or removal.")).toBeInTheDocument();
  });
});

describe("where agents run", () => {
  it("says this server runs them, and offers no move", async () => {
    open();
    expect(await screen.findByText(/^This server runs the agents, on this machine, since /)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Run agents here" })).toBeNull();
  });

  it("moves them here from another machine once what that does is read, against the hold as seen", async () => {
    open(base({ hold: { ...base().hold, host_id: "bbbbbbbb-2222", holder_here: false } }));
    const sent: unknown[] = [];
    server.post(`${PATH}/here`, (body: unknown) => {
      sent.push(body);
      return {};
    });
    expect(await screen.findByText(/^Another machine runs the agents, since /)).toBeInTheDocument();
    expect(screen.getByText("Running them: machine bbbbbbbb. This one: machine aaaaaaaa.")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Run agents here" }));
    const dialog = screen.getByRole("dialog", { name: "Run agents on this machine?" });
    expect(within(dialog).getByText(/^Runs under way there end, interrupted\./)).toBeInTheDocument();
    expect(within(dialog).getByText(/can be abandoned, never removed from here/)).toBeInTheDocument();
    expect(within(dialog).getByText("Nothing starts for 30 seconds after the move.")).toBeInTheDocument();
    // The cursor starts on Cancel: Enter does not move them unread.
    expect(within(dialog).getByRole("button", { name: "Cancel" })).toHaveFocus();
    fireEvent.click(within(dialog).getByRole("button", { name: "Run agents here" }));
    await waitFor(() => expect(sent).toEqual([{ understood: true, seen: { host_id: "bbbbbbbb-2222", fence: 3 } }]));
  });

  it("offers no move on a server not started to run agents", async () => {
    open(base({ can_hold: false, hold: { ...base().hold, host_id: "bbbbbbbb-2222", holder_here: false } }));
    expect(
      await screen.findByText(/^This server was not started to run agents, so it cannot take them\./),
    ).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Run agents here" })).toBeNull();
  });

  it("says why a move was refused while the other machine still holds them", async () => {
    open(base({ hold: { ...base().hold, host_id: "bbbbbbbb-2222", holder_here: false } }));
    server.post(`${PATH}/here`, refuse(409, "holder alive", "holder_alive"));
    fireEvent.click(await screen.findByRole("button", { name: "Run agents here" }));
    const dialog = screen.getByRole("dialog");
    fireEvent.click(within(dialog).getByRole("button", { name: "Run agents here" }));
    expect(
      await within(dialog).findByText(/^Quadit on the other machine still holds the agents\./),
    ).toBeInTheDocument();
  });
});

describe("whose setup the agents work with", () => {
  it("says what each means, and is saved as it is picked", async () => {
    open(base({ setup: "clean" }));
    const clean = await screen.findByRole("radio", { name: "Clean setup" });
    expect(clean).toBeChecked();
    expect(clean).toHaveAccessibleDescription(/only what you tell them in Quadit/);
    const own = screen.getByRole("radio", { name: "My own setup" });
    expect(own).toHaveAccessibleDescription(/the sign-in you already have/);
    server.patch(PATH, base({ setup: "personal" }));
    fireEvent.click(own);
    await waitFor(() => expect(own).toBeChecked());
    expect(server.requests).toContain(`PATCH ${PATH}`);
  });
});

describe("programs and sign-ins", () => {
  it("says each program as found, its version and its sign-in, and how to sign in", async () => {
    open();
    const claude = (await screen.findByText("Claude Code")).closest("div") as HTMLElement;
    expect(within(claude).getByText(/Version 2\.1\.3/)).toBeInTheDocument();
    expect(within(claude).getByText("Signed in")).toBeInTheDocument();
    const codex = screen.getByText("Codex").closest("div") as HTMLElement;
    expect(within(codex).getByText("Not installed")).toBeInTheDocument();
  });

  it("says which variables of the server's own the programs are also given, by name, and the flag that sets them", async () => {
    open(base({ pass_env: ["AWS_PROFILE", "CLAUDE_CODE_USE_*"] }));
    expect(await screen.findByText("AWS_PROFILE, CLAUDE_CODE_USE_*")).toBeInTheDocument();
    expect(screen.getByText(/^Also given to the programs:/)).toBeInTheDocument();
    expect(screen.getByText(/--agents-pass-env/)).toBeInTheDocument();
  });

  it("says the programs get nothing more when the server passes nothing", async () => {
    open();
    expect(
      await screen.findByText(/^Also given to the programs: nothing from the server's own environment\./),
    ).toBeInTheDocument();
  });

  it("says until when a program is held after a usage limit", async () => {
    const held = base();
    held.logins[0] = { ...held.logins[0]!, held_until: now + 3_600_000, held_reason: "usage_limit", limit_streak: 2 };
    open(held);
    expect(await screen.findByText(/Held until .+, after a usage limit · 2 usage limits in a row/)).toBeInTheDocument();
  });

  it("shows how to sign in to a program that is there and not signed in, and of no other", async () => {
    const command = "CODEX_HOME=/data/agents/homes/codex /usr/local/bin/codex login";
    open(
      base({
        programs: base().programs.map((p) =>
          p.program === "codex" ? { ...p, found: true, version: "0.177.1", sign_in_command: command } : p,
        ),
      }),
    );
    expect(await screen.findByText(command)).toBeInTheDocument();
    expect(screen.getByText(/^Codex is not signed in. To sign it in, run this in a terminal/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Sign in to Codex" })).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Copy: Sign in to Codex" })).toBeInTheDocument();
    expect(screen.queryByText(/auth login/)).not.toBeInTheDocument();
  });

  it("signs it in with a button at the computer that runs the agents, with no command to type", async () => {
    const command = "/usr/local/bin/codex login";
    open(
      base({
        setup: "clean",
        can_sign_in: true,
        programs: base().programs.map((p) =>
          p.program === "codex" ? { ...p, found: true, sign_in_command: command } : p,
        ),
      }),
    );
    server.post(`${PATH}/sign-in`, { request: request({ kind: "sign_in" }) });
    fireEvent.click(await screen.findByRole("button", { name: "Sign in to Codex" }));
    expect(await screen.findByText(/^Finish signing in in your browser/)).toBeInTheDocument();
    expect(screen.getByText(/^With the clean setup, a program may need its own sign-in/)).toBeInTheDocument();
    expect(screen.queryByText(command)).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Sign in to Claude Code" })).not.toBeInTheDocument();
  });

  it("says that it looks, right after another setup, not that nobody is signed in", async () => {
    open(base({ logins: base().logins.map((l) => ({ ...l, signed_in: false, looking: true })) }));
    expect(await screen.findByText("Checking…")).toBeInTheDocument();
    expect(screen.queryByText("Not signed in")).not.toBeInTheDocument();
  });

  it("asks for no sign-in to a program that is not installed", async () => {
    open();
    expect(await screen.findByText("Not installed")).toBeInTheDocument();
    expect(screen.queryByText("Sign in to Codex")).not.toBeInTheDocument();
  });

  it("checks again as a request, and says so until it is answered", async () => {
    open();
    server.post(`${PATH}/check`, { request: request({}) });
    fireEvent.click(await screen.findByRole("button", { name: "Check again" }));
    server.get(PATH, base({ requests: [request({})] }));
    expect(await screen.findByRole("button", { name: "Checking…" })).toBeDisabled();
    expect(server.requests).toContain(`POST ${PATH}/check`);
  });

  it("says no machine runs agents yet when a request cannot be asked", async () => {
    open();
    server.post(`${PATH}/check`, refuse(409, "unbound", "agents_unbound"));
    fireEvent.click(await screen.findByRole("button", { name: "Check again" }));
    expect(await screen.findByText("No machine runs agents yet, so nothing can be asked of one.")).toBeInTheDocument();
  });
});

describe("what is held", () => {
  const held = { id: "qa", kind: "group" as const, words: "A run of SVA-12 that did not end", since: now - 60_000 };

  it("clears one as a request followed by its id, and says what still holds it when the machine refuses", async () => {
    open(base({ quarantine: [held] }));
    server.post(`${PATH}/quarantine/qa/clear`, { request: request({ id: "c1", kind: "quarantine_clear" }) });
    server.get("/api/v1/host-requests/c1", {
      request: request({
        id: "c1",
        kind: "quarantine_clear",
        state: "refused",
        reason: "still_held",
        answered_at: now,
        answer: { processes: [{ pid: 4242, command: "claude" }], unreadable: ["run.lock", "group.pid"] },
      }),
    });
    fireEvent.click(await screen.findByRole("button", { name: "Clear: A run of SVA-12 that did not end" }));
    expect(await screen.findByText(/^Still held: something it started is still running there/)).toBeInTheDocument();
    expect(screen.getByText(/Held by claude \(process 4242\)\./)).toBeInTheDocument();
    expect(screen.getByText(/Files it could not read: run\.lock, group\.pid\./)).toBeInTheDocument();
  });

  it("follows a clear by reading the page again when the request cannot be read by its id", async () => {
    open(base({ quarantine: [held] }));
    server.post(`${PATH}/quarantine/qa/clear`, { request: request({ id: "c1", kind: "quarantine_clear" }) });
    server.get("/api/v1/host-requests/c1", refuse(404, "no such route", "not_found"));
    server.get(
      PATH,
      base({
        quarantine: [held],
        requests: [request({ id: "c1", kind: "quarantine_clear", state: "refused", reason: "still_held" })],
      }),
    );
    fireEvent.click(await screen.findByRole("button", { name: "Clear: A run of SVA-12 that did not end" }));
    expect(await screen.findByText(/^Still held: something it started is still running there/)).toBeInTheDocument();
  });

  it("clears an earlier machine's at once: no request to follow, and the page read again", async () => {
    open(base({ quarantine: [{ ...held, foreign: true }] }));
    expect(await screen.findByText("Of an earlier machine")).toBeInTheDocument();
    server.post(`${PATH}/quarantine/qa/clear`, { request: null, cleared: true });
    server.get(PATH, base());
    fireEvent.click(screen.getByRole("button", { name: "Clear: A run of SVA-12 that did not end" }));
    expect(await screen.findByText("Nothing is held.")).toBeInTheDocument();
  });

  it("says when nothing is held", async () => {
    open();
    expect(await screen.findByText("Nothing is held.")).toBeInTheDocument();
  });
});

describe("leftover folders", () => {
  it("lists them on request, each with its path to copy, its size and when it changed", async () => {
    open();
    const asked = request({ id: "l1", kind: "leftovers" });
    server.post(`${PATH}/leftovers`, { request: asked });
    // The holder names when a folder changed `mtime`; the page reads either.
    server.get("/api/v1/host-requests/l1", {
      request: {
        ...asked,
        state: "done",
        answered_at: now,
        answer: { folders: [{ path: "/data/agents/work/7f3a", size: 2048, mtime: now - 86_400_000 }] },
      },
    });
    fireEvent.click(await screen.findByRole("button", { name: "List them" }));
    const list = await screen.findByRole("list", { name: "Leftover folders" });
    expect(within(list).getByText("/data/agents/work/7f3a")).toBeInTheDocument();
    expect(within(list).getByText(/^2(\.0)? KB/)).toBeInTheDocument();
  });
});

describe("requests", () => {
  it("says why one was refused, with what is in use as counts", async () => {
    open(
      base({
        requests: [
          request({
            kind: "source_set",
            state: "refused",
            reason: "in_use",
            answered_at: now,
            answer: { runs: 2, operations: 1, quarantined: 0 },
          }),
        ],
      }),
    );
    expect(await screen.findByText("Set a project's folder")).toBeInTheDocument();
    expect(screen.getByText("In use: 2 agents and 1 merge or removal. Try again once they end.")).toBeInTheDocument();
    expect(screen.getByText("Refused")).toBeInTheDocument();
  });
});
