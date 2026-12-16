// A stand-in for a computer that runs agents, for the specs: made and
// registered as the app on it would, with Claude Code found and signed in,
// it calls the routes a real one calls (folders, claim, accept, steps, end,
// watch) with its own token. No program is ever started.

import { randomUUID } from "node:crypto";
import { type APIRequestContext, expect } from "@playwright/test";
import { currentRun, fromOwnPage, WORKSPACE } from "./run";

const API = `/api/v1/w/${WORKSPACE.slug}`;

/**
 * A computer of the person whose requests `request` makes, named `name`,
 * with a folder for each project key in `folders`.
 */
export async function standInComputer(request: APIRequestContext, name: string, ...folders: string[]) {
  const made = await request.post(`${API}/runners`, { data: { name }, headers: fromOwnPage(currentRun().url) });
  expect(made.status()).toBe(201);
  const { token } = (await made.json()) as { token: string };
  const headers = { Authorization: `Bearer ${token}` };
  const call = async (method: "GET" | "POST" | "PUT", path: string, data?: unknown) => {
    const res = await request.fetch(`${API}${path}`, { method, data, headers });
    expect(res.ok(), `${method} ${path}: ${await res.text()}`).toBe(true);
    return (await res.json()) as Record<string, unknown>;
  };
  await call("PUT", "/runner", {
    machine_id: randomUUID().replaceAll("-", "").slice(0, 16),
    version: "0.13.0",
    programs: [{ program: "claude", version: "2.1.3", signed_in: true }],
  });
  const tie = (projectKey: string) =>
    call("PUT", `/runner/folders/${projectKey}`, { label: "~/devel/game", mode: "in_place" });
  for (const key of folders) await tie(key);

  return {
    /** Ties a folder for the project with this key, as `quadit runner add` does. */
    tie,
    /** Takes the next run it may take, at once; the run's reports name the claim. */
    async claim() {
      const { claim } = (await call("POST", "/runner/claim?wait=0")) as {
        claim: { run: { id: string; claim_id: string } } | null;
      };
      expect(claim).not.toBeNull();
      const { id, claim_id } = claim?.run ?? { id: "", claim_id: "" };
      const runs = `/runner/runs/${id}`;
      const report = (what: string, more: Record<string, unknown>) =>
        call("POST", `${runs}/${what}`, { id: randomUUID(), claim_id, ...more });
      return {
        accept: () => report("accept", { program_session: randomUUID() }),
        steps: (...steps: { tool?: string; text?: string }[]) => report("steps", { steps }),
        end: (state: string, final?: string) => report("end", { state, ...(final ? { final } : {}) }),
        watch: () => call("GET", `${runs}/watch?claim_id=${claim_id}&wait=0`),
      };
    },
  };
}
