// @vitest-environment jsdom
// How much of an agent's work shows (detail/transcript/shows.ts): everything
// until the person says otherwise, their choice kept by the server, a
// choice this browser kept before sent up once and then forgotten, and
// anything kept that is not a choice read as everything.

import { act, renderHook } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const patch = vi.fn<(path: string, body: unknown) => Promise<unknown>>();

beforeEach(() => {
  patch.mockReset();
  patch.mockResolvedValue({});
  vi.doMock("@/data/api", async (real) => ({
    ...(await real<typeof import("@/data/api")>()),
    api: { patch },
  }));
});

afterEach(() => {
  localStorage.clear();
  vi.doUnmock("@/data/api");
  vi.resetModules();
});

const load = () => import("@/detail/transcript/shows");
const KEY = "quadit.transcript";

describe("the transcript setting", () => {
  it("shows everything until changed, and saves the change to the account", async () => {
    const shows = await load();
    const { result } = renderHook(() => shows.useTranscriptShows());
    expect(result.current).toBe("all");
    await act(() => shows.setTranscriptShows("quiet"));
    expect(result.current).toBe("quiet");
    expect(patch).toHaveBeenCalledWith("/api/v1/auth/me", { transcript: "quiet" });
    expect(localStorage.getItem(KEY)).toBeNull();
  });

  it("keeps a change on the page when the server cannot be told, and says so", async () => {
    patch.mockRejectedValueOnce(new Error("offline"));
    const { toast } = await import("@/lib/toast");
    const said = vi.spyOn(toast, "error");
    const shows = await load();
    const { result } = renderHook(() => shows.useTranscriptShows());
    await act(() => shows.setTranscriptShows("messages"));
    expect(result.current).toBe("messages");
    expect(said).toHaveBeenCalledOnce();
  });

  it("takes the account's choice, and forgets the one this browser kept", async () => {
    localStorage.setItem(KEY, JSON.stringify("quiet"));
    const shows = await load();
    const { result } = renderHook(() => shows.useTranscriptShows());
    expect(result.current).toBe("quiet");
    await act(() => shows.adoptAccountTranscript("messages"));
    expect(result.current).toBe("messages");
    expect(localStorage.getItem(KEY)).toBeNull();
    expect(patch).not.toHaveBeenCalled();
  });

  it("sends up once what this browser kept when the account has none, then forgets it", async () => {
    localStorage.setItem(KEY, JSON.stringify("quiet"));
    const shows = await load();
    const { result } = renderHook(() => shows.useTranscriptShows());
    await act(() => shows.adoptAccountTranscript(undefined));
    expect(result.current).toBe("quiet");
    expect(patch).toHaveBeenCalledExactlyOnceWith("/api/v1/auth/me", { transcript: "quiet" });
    expect(localStorage.getItem(KEY)).toBeNull();
    // The next load finds the account's choice; nothing is sent again.
    await act(() => shows.adoptAccountTranscript("quiet"));
    expect(patch).toHaveBeenCalledOnce();
  });

  it("keeps what this browser kept when sending it up fails, to send it on the next load", async () => {
    localStorage.setItem(KEY, JSON.stringify("messages"));
    patch.mockRejectedValueOnce(new Error("offline"));
    const shows = await load();
    await shows.adoptAccountTranscript("");
    expect(localStorage.getItem(KEY)).toBe(JSON.stringify("messages"));
  });

  it("reads what is not a choice as everything", async () => {
    localStorage.setItem(KEY, JSON.stringify("loud"));
    const shows = await load();
    const { result } = renderHook(shows.useTranscriptShows);
    expect(result.current).toBe("all");
    await act(() => shows.adoptAccountTranscript("loud"));
    expect(result.current).toBe("all");
    expect(patch).not.toHaveBeenCalled();
  });
});
