// @vitest-environment jsdom
// How much of an agent's work shows (detail/transcript/shows.ts): everything
// until the person says otherwise, their choice kept for the next visit, and
// anything kept that is not a choice read as everything.

import { act, renderHook } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

afterEach(() => {
  localStorage.clear();
  vi.resetModules();
});

const load = () => import("@/detail/transcript/shows");

describe("the transcript setting", () => {
  it("shows everything until changed, and keeps the change", async () => {
    const shows = await load();
    const { result } = renderHook(() => shows.useTranscriptShows());
    expect(result.current).toBe("all");
    act(() => shows.setTranscriptShows("quiet"));
    expect(result.current).toBe("quiet");

    vi.resetModules();
    const again = renderHook((await load()).useTranscriptShows);
    expect(again.result.current).toBe("quiet");
  });

  it("reads what is not a choice as everything", async () => {
    localStorage.setItem("quadit.transcript", JSON.stringify("loud"));
    const { result } = renderHook((await load()).useTranscriptShows);
    expect(result.current).toBe("all");
  });
});
