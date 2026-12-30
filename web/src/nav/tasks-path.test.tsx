// @vitest-environment jsdom
// Where links to a project's tasks lead (nav/tasks-path.ts): the layout the
// tasks were last shown in, each project its own, kept for the next visit.

import { renderHook } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { TasksLayout } from "@/nav/tasks-path";

const sva = { id: "p1", key: "SVA" };
const ops = { id: "p2", key: "OPS" };

/** The module as a page load finds it, which is when it reads what the browser kept. */
async function load() {
  vi.resetModules();
  const { useStore } = await import("@/data/store");
  useStore.setState({ slug: "acme" });
  const paths = await import("@/nav/tasks-path");
  return {
    path: renderHook(() => paths.useTasksPath()).result,
    show: (id: string, layout: TasksLayout) => renderHook(() => paths.useKeepTasksLayout(id, layout)).unmount(),
  };
}

beforeEach(() => localStorage.clear());

describe("the way to a project's tasks", () => {
  it("is the list until the board was shown, for that project alone", async () => {
    const { path, show } = await load();
    expect(path.current(sva)).toBe("/acme/p/SVA/tasks");
    show("p1", "board");
    expect(path.current(sva)).toBe("/acme/p/SVA/board");
    expect(path.current(ops)).toBe("/acme/p/OPS/tasks");
    show("p1", "list");
    expect(path.current(sva)).toBe("/acme/p/SVA/tasks");
  });

  it("is kept for the next visit", async () => {
    (await load()).show("p1", "board");
    expect((await load()).path.current(sva)).toBe("/acme/p/SVA/board");
  });

  it("is the list when what was kept is not a layout", async () => {
    localStorage.setItem("quadit.tasks.layout", JSON.stringify({ p1: "gone" }));
    expect((await load()).path.current(sva)).toBe("/acme/p/SVA/tasks");
  });
});
