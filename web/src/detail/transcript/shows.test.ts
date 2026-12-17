// @vitest-environment jsdom
// How much of an agent's work shows (detail/transcript/shows.ts): everything
// until the person says otherwise, their choice kept by the server and read
// from their account, saves sent in the order made.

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

describe("the transcript setting", () => {
  it("shows everything until changed, and saves the change to the account", async () => {
    const shows = await load();
    const { result } = renderHook(() => shows.useTranscriptShows());
    expect(result.current).toBe("all");
    await act(() => shows.setTranscriptShows("quiet"));
    expect(result.current).toBe("quiet");
    expect(patch).toHaveBeenCalledWith("/api/v1/auth/me", { transcript: "quiet" });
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

  it("takes the account's choice as the session loads, and reads what is not a choice as everything", async () => {
    localStorage.setItem("quadit.transcript", JSON.stringify("quiet"));
    const shows = await load();
    const { result } = renderHook(() => shows.useTranscriptShows());
    // What a browser kept is nobody's choice: the account's is.
    expect(result.current).toBe("all");
    act(() => shows.takeAccountTranscript("messages"));
    expect(result.current).toBe("messages");
    act(() => shows.takeAccountTranscript("loud"));
    expect(result.current).toBe("all");
    act(() => shows.takeAccountTranscript(undefined));
    expect(result.current).toBe("all");
    expect(patch).not.toHaveBeenCalled();
  });

  it("sends two quick changes one after the other, so the last one made is the one kept", async () => {
    const answers: (() => void)[] = [];
    patch.mockImplementation((_path, body) => {
      sent.push(body);
      return new Promise((resolve) => answers.push(() => resolve({})));
    });
    const sent: unknown[] = [];
    const shows = await load();
    const first = shows.setTranscriptShows("quiet");
    const last = shows.setTranscriptShows("messages");
    await vi.waitFor(() => expect(sent).toHaveLength(1));
    expect(sent).toEqual([{ transcript: "quiet" }]);
    answers[0]?.();
    await first;
    await vi.waitFor(() => expect(sent).toHaveLength(2));
    answers[1]?.();
    await last;
    expect(sent).toEqual([{ transcript: "quiet" }, { transcript: "messages" }]);
  });
});
