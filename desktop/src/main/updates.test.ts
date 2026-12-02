import { mkdtempSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { describe, expect, it, vi } from "vitest";
import type { Fetch } from "@/main/probe";
import { compareVersions, newerRelease, RELEASES_API, UpdateWatch } from "@/main/updates";

const release = (tag: string, extra: object = {}) => ({
  tag_name: tag,
  html_url: `https://github.com/agrigoryan/quadit/releases/tag/${tag}`,
  ...extra,
});

describe("newerRelease", () => {
  it("finds the newest desktop release above the running version", () => {
    const releases = [
      release("v2.0.0"),
      release("desktop-v0.2.0"),
      release("desktop-v0.10.1"),
      release("desktop-v0.3.0"),
    ];
    expect(newerRelease(releases, "0.1.0")).toEqual({
      version: "0.10.1",
      url: "https://github.com/agrigoryan/quadit/releases/tag/desktop-v0.10.1",
    });
  });

  it("skips drafts, pre-releases, the server's tags and what is not newer", () => {
    const releases = [
      release("desktop-v9.0.0", { draft: true }),
      release("desktop-v8.0.0", { prerelease: true }),
      release("v7.0.0"),
      release("desktop-vnext"),
      release("desktop-v0.1.0"),
    ];
    expect(newerRelease(releases, "0.1.0")).toBeNull();
  });

  it("gives a beta the newer betas and releases, and a release only releases", () => {
    const releases = [
      release("desktop-v0.1.0-beta.15", { prerelease: true }),
      release("desktop-v0.1.0-beta.14", { prerelease: true }),
      release("desktop-v0.1.0-beta.9", { prerelease: true }),
    ];
    expect(newerRelease(releases, "0.1.0-beta.12")?.version).toBe("0.1.0-beta.15");
    expect(newerRelease(releases, "0.1.0-beta.15")).toBeNull();
    expect(newerRelease(releases, "0.1.0-beta.15.1")).toBeNull();
    expect(newerRelease(releases, "0.1.0-beta.14.1")?.version).toBe("0.1.0-beta.15");
    expect(newerRelease([...releases, release("desktop-v0.1.0")], "0.1.0-beta.15")?.version).toBe("0.1.0");
    expect(newerRelease([...releases, release("desktop-v0.2.0-beta.1", { prerelease: true })], "0.1.0")).toBeNull();
  });
});

describe("release pages", () => {
  it("are only the project's own release pages on GitHub", () => {
    for (const url of [
      "https://github.com/agrigoryan/quadit-evil/releases/tag/desktop-v9.0.0",
      "https://github.com/agrigoryan/quadit/../evil/releases/tag/desktop-v9.0.0",
      "http://github.com/agrigoryan/quadit/releases/tag/desktop-v9.0.0",
      "https://github.com.evil.com/agrigoryan/quadit/releases/tag/desktop-v9.0.0",
      "https://evil.com/agrigoryan/quadit/releases/tag/desktop-v9.0.0",
      "file:///Applications/Calculator.app",
      "smb://evil/share",
    ]) {
      expect(newerRelease([release("desktop-v9.0.0", { html_url: url })], "0.1.0"), url).toBeNull();
    }
  });

  it("are checked again when read back from the last check", () => {
    const file = join(mkdtempSync(join(tmpdir(), "quadit-desktop-updates-")), "update-check.json");
    writeFileSync(
      file,
      JSON.stringify({ checkedAt: Date.now(), told: "9.0.0", latest: { version: "9.0.0", url: "file:///etc/passwd" } }),
    );
    const fetcher: Fetch = async () => Response.json([]);
    expect(new UpdateWatch(file, "0.1.0", fetcher, vi.fn(), vi.fn()).available).toBeNull();
  });
});

describe("compareVersions", () => {
  it("orders by number, not by text", () => {
    expect(compareVersions("0.10.0", "0.9.9")).toBe(1);
    expect(compareVersions("1.2.3", "1.2.4")).toBe(-1);
    expect(compareVersions("junk", "0.0.1")).toBe(-1);
    expect(compareVersions("0.0.1", "junk")).toBe(1);
  });

  it("puts a pre-release before its release, and orders pre-releases by their parts", () => {
    expect(compareVersions("1.0.0", "1.0.0-beta.1")).toBe(1);
    expect(compareVersions("0.1.0-beta.15", "0.1.0-beta.14")).toBe(1);
    expect(compareVersions("0.1.0-beta.10", "0.1.0-beta.9")).toBe(1);
    expect(compareVersions("0.1.0-beta.14.1", "0.1.0-beta.14")).toBe(1);
    expect(compareVersions("0.1.0-beta.14.1", "0.1.0-beta.15")).toBe(-1);
    expect(compareVersions("1.0.0-alpha", "1.0.0-beta")).toBe(-1);
    expect(compareVersions("1.0.0-1", "1.0.0-beta")).toBe(-1);
    expect(compareVersions("0.1.0-beta.15", "0.1.0-beta.15")).toBe(0);
  });
});

describe("UpdateWatch", () => {
  function setUp(releases: object[]) {
    const file = join(mkdtempSync(join(tmpdir(), "quadit-desktop-updates-")), "update-check.json");
    const asked: string[] = [];
    const fetcher: Fetch = async (url) => {
      asked.push(url);
      return Response.json(releases);
    };
    const news = vi.fn();
    const tell = vi.fn();
    return { file, asked, fetcher, news, tell };
  }

  it("tells once about a newer release and checks at most once a day", async () => {
    const { file, asked, fetcher, news, tell } = setUp([release("desktop-v0.2.0")]);
    const first = new UpdateWatch(file, "0.1.0", fetcher, news, tell);
    first.start();
    await vi.waitFor(() => expect(tell).toHaveBeenCalledTimes(1));
    first.stop();
    expect(asked).toEqual([RELEASES_API]);
    expect(first.available).toEqual({
      version: "0.2.0",
      url: "https://github.com/agrigoryan/quadit/releases/tag/desktop-v0.2.0",
    });
    expect(news).toHaveBeenLastCalledWith({
      version: "0.2.0",
      url: "https://github.com/agrigoryan/quadit/releases/tag/desktop-v0.2.0",
    });

    // A restart within the day: no new request, no second notice, the menu item stays.
    const second = new UpdateWatch(file, "0.1.0", fetcher, news, tell);
    second.start();
    second.stop();
    await new Promise((settle) => setTimeout(settle, 20));
    expect(asked).toHaveLength(1);
    expect(tell).toHaveBeenCalledTimes(1);
    expect(second.available?.version).toBe("0.2.0");

    // Once the app is that version, there is nothing to say.
    expect(new UpdateWatch(file, "0.2.0", fetcher, news, tell).available).toBeNull();
  });
  /** A fetcher answering GitHub's pages of releases, the first page first; asked for one past the last, it fails. */
  function paged(pages: object[][]): { asked: string[]; fetcher: Fetch } {
    const asked: string[] = [];
    const fetcher: Fetch = async (url) => {
      asked.push(url);
      const page = Number(new URL(url).searchParams.get("page") ?? "1");
      const answer = pages[page - 1];
      return answer ? Response.json(answer) : new Response("gone", { status: 500 });
    };
    return { asked, fetcher };
  }

  const servers = (from: number, count: number) => Array.from({ length: count }, (_, i) => release(`v1.${from + i}.0`));

  it("reads the next pages until one holds a desktop release, and no further", async () => {
    const { file, news, tell } = setUp([]);
    const { asked, fetcher } = paged([
      servers(0, 100),
      servers(100, 100),
      [...servers(200, 10), release("desktop-v0.3.0"), ...servers(210, 89)],
      [release("desktop-v0.2.0")],
    ]);
    const watch = new UpdateWatch(file, "0.1.0", fetcher, news, tell);
    watch.start();
    await vi.waitFor(() => expect(tell).toHaveBeenCalledTimes(1));
    watch.stop();
    expect(asked).toEqual([RELEASES_API, `${RELEASES_API}&page=2`, `${RELEASES_API}&page=3`]);
    expect(watch.available?.version).toBe("0.3.0");
  });

  it("reads five pages at most", async () => {
    const { file, news, tell } = setUp([]);
    const { asked, fetcher } = paged(Array.from({ length: 8 }, (_, i) => servers(i * 100, 100)));
    const watch = new UpdateWatch(file, "0.1.0", fetcher, news, tell);
    watch.start();
    await vi.waitFor(() => expect(asked).toHaveLength(5));
    await new Promise((settle) => setTimeout(settle, 20));
    watch.stop();
    expect(asked).toHaveLength(5);
  });

  it("keeps what it knew when a check fails or finds no desktop release", async () => {
    const { file, news, tell } = setUp([]);
    writeFileSync(
      file,
      JSON.stringify({
        checkedAt: 0,
        latest: { version: "0.2.0", url: "https://github.com/agrigoryan/quadit/releases/tag/desktop-v0.2.0" },
        told: "0.2.0",
      }),
    );
    for (const pages of [[servers(0, 100)], [servers(0, 3)]]) {
      const { asked, fetcher } = paged(pages);
      const watch = new UpdateWatch(file, "0.1.0", fetcher, news, tell);
      watch.start();
      await vi.waitFor(() => expect(asked.length).toBeGreaterThan(0));
      await new Promise((settle) => setTimeout(settle, 20));
      watch.stop();
      expect(watch.available?.version).toBe("0.2.0");
    }
  });
});
