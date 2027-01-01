// @vitest-environment jsdom
// An agent whose program cannot work yet (insights/agents/sign-in.tsx), and
// a new install's programs (insights/agents/first-agents.tsx): said in
// words, with the button that signs one in for whoever can, and followed
// until it ended.

import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter } from "react-router";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { useSession } from "@/auth/session";
import type { AgentsHost } from "@/data/agents-host";
import { clearStore, loadBootstrap } from "@/data/store";
import { FirstAgents } from "@/insights/agents/first-agents";
import { ProgramNotice } from "@/insights/agents/sign-in";
import { type FakeServer, fakeServer } from "@/test/fake-server";
import { WithQuery } from "@/test/query";
import type { Member, Project, User, Workspace } from "@/types/core";

const HOST = "/api/v1/w/acme/agents/host";
const SIGN_IN = "/api/v1/admin/agents/sign-in";
const ann = { user_id: "u1", handle: "ann", name: "Ann", kind: "person", role: "owner" } as Member;
const dex = { user_id: "a1", handle: "dex", name: "Dex", kind: "agent", role: "member", program: "codex" } as Member;
let server: FakeServer;

function host(codex: "in" | "out" | "missing" | "looking", over: Partial<AgentsHost> = {}): AgentsHost {
  return {
    enabled: true,
    setup: "clean",
    can_sign_in: true,
    programs: [
      { program: "claude", found: true, models: [], checked_at: 1 },
      { program: "codex", found: codex !== "missing", models: [], checked_at: 1 },
    ],
    logins: [
      { program: "claude", signed_in: false },
      { program: "codex", signed_in: codex === "in", looking: codex === "looking" },
    ],
    ...over,
  };
}

function start(admin: boolean, projects: Project[] = []) {
  useSession.setState({ user: { id: "u1", name: "Ann", is_admin: admin } as User });
  loadBootstrap("acme", {
    seq: 1,
    me: ann,
    user: { id: "u1" } as User,
    workspace: { id: "w1", slug: "acme" } as Workspace,
    members: [ann, dex],
    projects,
  });
}

const show = (what: React.ReactNode) => render(<MemoryRouter>{what}</MemoryRouter>, { wrapper: WithQuery });

beforeEach(() => {
  server = fakeServer();
  localStorage.clear();
  start(true);
});

afterEach(() => {
  vi.unstubAllGlobals();
  clearStore();
});

describe("an agent whose program is not signed in", () => {
  it("is signed in with a button, and the notice goes once it is", async () => {
    server.get(HOST, host("out"));
    show(<ProgramNotice agent={dex} />);
    expect(await screen.findByText(/^Codex is not signed in, so Dex cannot start work yet/)).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Or use your own setup" })).toHaveAttribute("href", "/admin/agents");
    const asked = { id: "q1", kind: "sign_in", state: "open", asked_at: 1 };
    server.post(SIGN_IN, { request: asked });
    server.get("/api/v1/host-requests/q1", { request: asked });
    fireEvent.click(screen.getByRole("button", { name: "Sign in to Codex" }));
    expect(await screen.findByText(/^Finish signing in in your browser/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Open the sign-in again" })).toBeEnabled();
    server.get(HOST, host("in"));
    server.get("/api/v1/host-requests/q1", {
      request: { ...asked, state: "done", answered_at: 2, answer: { signed_in: true } },
    });
    await waitFor(() => expect(screen.queryByText(/is not signed in/)).not.toBeInTheDocument(), { timeout: 3000 });
  });

  it("says so when it ended with nobody signed in, and can be tried again", async () => {
    server.get(HOST, host("out"));
    show(<ProgramNotice agent={dex} />);
    server.post(SIGN_IN, {
      request: { id: "q1", kind: "sign_in", state: "done", asked_at: 1, answered_at: 2, answer: { signed_in: false } },
    });
    fireEvent.click(await screen.findByRole("button", { name: "Sign in to Codex" }));
    expect(await screen.findByText(/^The sign-in was not finished/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Sign in to Codex" })).toBeEnabled();
  });

  it("sends an install admin elsewhere to the page that says how, and tells a member who fixes it", async () => {
    server.get(HOST, host("out", { can_sign_in: false }));
    const { unmount } = show(<ProgramNotice agent={dex} />);
    expect(await screen.findByRole("link", { name: "Fix it in Admin → Agents" })).toBeInTheDocument();
    unmount();
    start(false);
    show(<ProgramNotice agent={dex} />);
    expect(await screen.findByText(/An install admin fixes that/)).toBeInTheDocument();
    expect(screen.queryByRole("link")).not.toBeInTheDocument();
  });

  it("is not told of a program being looked at, nor of an agent with an account of its own", async () => {
    server.get(HOST, host("looking"));
    const { container } = show(
      <>
        <ProgramNotice agent={dex} />
        <ProgramNotice agent={{ ...dex, account_id: "acc" }} />
      </>,
    );
    await waitFor(() => expect(server.requests).toContain(`GET ${HOST}`));
    await new Promise((done) => setTimeout(done, 20));
    expect(container).toBeEmptyDOMElement();
  });
});

describe("a new install's programs", () => {
  const sva = { id: "p1", key: "SVA", name: "Svarog" } as Project;

  it("are shown with how each is, until put away", async () => {
    server.get(HOST, host("missing", { enabled: false }));
    const { unmount } = show(<FirstAgents />);
    expect(await screen.findByRole("button", { name: "Sign in to Claude Code" })).toBeInTheDocument();
    expect(screen.getByText("Not installed")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Turn on agents" })).toBeEnabled();
    fireEvent.click(screen.getByRole("button", { name: "Not now" }));
    expect(screen.queryByText("Get your agents ready")).not.toBeInTheDocument();
    unmount();
    show(<FirstAgents />);
    expect(screen.queryByText("Get your agents ready")).not.toBeInTheDocument();
  });

  it("are shown no more once there is a project and one of them works, nor to a member", async () => {
    start(true, [sva]);
    server.get(HOST, host("in"));
    const { unmount } = show(<FirstAgents />);
    await waitFor(() => expect(server.requests).toContain(`GET ${HOST}`));
    await new Promise((done) => setTimeout(done, 20));
    expect(screen.queryByText("Get your agents ready")).not.toBeInTheDocument();
    unmount();
    start(false);
    show(<FirstAgents />);
    expect(screen.queryByText("Get your agents ready")).not.toBeInTheDocument();
  });
});
