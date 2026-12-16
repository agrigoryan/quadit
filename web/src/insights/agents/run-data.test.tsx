// @vitest-environment jsdom
// Older runs (insights/agents/run-data.ts useRuns): a failed
// fetch is reported, so a page does not show the store's recent ones as all
// there are, and it is tried again when the live stream comes back.

import { act, renderHook, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { useRuns } from "@/insights/agents/run-data";
import { api, ApiError } from "@/data/api";
import { clearStore, useStore } from "@/data/store";
import { WithQuery } from "@/test/query";

const all = () => true;

beforeEach(() => {
  clearStore();
  useStore.setState({ slug: "acme", stream: "live" });
});

afterEach(() => vi.restoreAllMocks());

describe("useRuns", () => {
  it("reports a failed fetch, and clears it once a fetch on reconnect works", async () => {
    const get = vi.spyOn(api, "get").mockRejectedValue(new ApiError(500, { message: "database is down" }));
    const { result } = renderHook(() => useRuns("limit=300", all), { wrapper: WithQuery });
    await waitFor(() => expect(result.current.loading).toBe(false));
    expect(result.current.error).toBe("database is down");

    get.mockResolvedValue({ runs: [] });
    act(() => useStore.setState({ stream: "down" }));
    act(() => useStore.setState({ stream: "live" }));
    await waitFor(() => expect(result.current.error).toBe(""));
  });
});
