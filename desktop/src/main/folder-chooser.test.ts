import type {
  BrowserWindow,
  IpcMain,
  IpcMainEvent,
  IpcMainInvokeEvent,
  OpenDialogOptions,
  OpenDialogReturnValue,
  WebContents,
} from "electron";
import { describe, expect, it } from "vitest";
import { dialogOptions, FolderChooser } from "@/main/folder-chooser";
import { BRIDGE_CHOOSE_FOLDER, BRIDGE_LOCAL_ORIGIN } from "@/shared/bridge";

const LOCAL = "http://127.0.0.1:4780";

/** A page at `url`: its web contents, and the event it sends (from its main frame unless `subframe`). */
function page(url: string, subframe = false) {
  const mainFrame = { url };
  const sender = { mainFrame } as unknown as WebContents;
  const senderFrame = subframe ? { url } : mainFrame;
  return { sender, event: { sender, senderFrame } as unknown as IpcMainInvokeEvent };
}

/**
 * A chooser whose server on this computer is at `local`, every page in one
 * window (none with `windowless`), and whose dialog answers when the test
 * says (`answer`).
 */
function setUp(local: string | null = LOCAL, windowless = false) {
  const win = {} as BrowserWindow;
  const shown: { win: BrowserWindow; options: OpenDialogOptions }[] = [];
  const answers: ((value: OpenDialogReturnValue) => void)[] = [];
  const chooser = new FolderChooser({
    localOrigin: () => local,
    windowOf: () => (windowless ? null : win),
    showOpenDialog: (to, options) => {
      shown.push({ win: to, options });
      return new Promise((done) => answers.push(done));
    },
  });
  const answer = async (value: OpenDialogReturnValue) => {
    await Promise.resolve();
    answers.shift()?.(value);
  };
  return { chooser, win, shown, answer };
}

describe("FolderChooser.choose", () => {
  it("shows the system's folder dialog over the page's window, and gives the folder chosen", async () => {
    const { chooser, win, shown, answer } = setUp();
    const chosen = chooser.choose(page(`${LOCAL}/acme/settings`).event, "/Users/lou/code");
    await answer({ canceled: false, filePaths: ["/Users/lou/code/app", "/Users/lou/other"] });
    expect(await chosen).toBe("/Users/lou/code/app");
    expect(shown).toEqual([
      { win, options: { properties: ["openDirectory", "createDirectory"], defaultPath: "/Users/lou/code" } },
    ]);
  });

  it("gives null when the person cancels, or the dialog gives no folder", async () => {
    const { chooser, answer } = setUp();
    const cancelled = chooser.choose(page(LOCAL).event, undefined);
    await answer({ canceled: true, filePaths: [] });
    expect(await cancelled).toBeNull();
    const none = chooser.choose(page(LOCAL).event, undefined);
    await answer({ canceled: false, filePaths: [] });
    expect(await none).toBeNull();
  });

  it("shows one dialog at a time in a window: asked again meanwhile, it gives null, and once it is closed asks again", async () => {
    const { chooser, shown, answer } = setUp();
    const first = chooser.choose(page(LOCAL).event, undefined);
    expect(await chooser.choose(page(LOCAL).event, undefined)).toBeNull();
    expect(shown).toHaveLength(1);
    await answer({ canceled: false, filePaths: ["/a"] });
    expect(await first).toBe("/a");
    const again = chooser.choose(page(LOCAL).event, undefined);
    await answer({ canceled: false, filePaths: ["/b"] });
    expect(await again).toBe("/b");
    expect(shown).toHaveLength(2);
  });

  it("lets the window have the dialog again after one failed", async () => {
    let shown = 0;
    const failing = new FolderChooser({
      localOrigin: () => LOCAL,
      windowOf: () => ({}) as BrowserWindow,
      showOpenDialog: () => {
        shown++;
        return Promise.reject(new Error("no dialog"));
      },
    });
    const { event } = page(LOCAL);
    await expect(failing.choose(event, undefined)).rejects.toThrow("no dialog");
    await expect(failing.choose(event, undefined)).rejects.toThrow("no dialog");
    expect(shown).toBe(2);
  });

  it("refuses a page of any other origin, a frame inside a page, and any page while there is no server on this computer", async () => {
    const { chooser, shown } = setUp();
    for (const url of [
      "https://q.example/acme",
      "http://127.0.0.1:4781/acme",
      "http://localhost:4780/",
      "file:///app/pages/servers.html",
    ]) {
      await expect(chooser.choose(page(url).event, undefined)).rejects.toThrow(/server on this computer/);
    }
    await expect(chooser.choose(page(LOCAL, true).event, undefined)).rejects.toThrow(/server on this computer/);
    const noFrame = { sender: page(LOCAL).sender, senderFrame: null } as unknown as IpcMainInvokeEvent;
    await expect(chooser.choose(noFrame, undefined)).rejects.toThrow(/server on this computer/);
    await expect(setUp(null).chooser.choose(page(LOCAL).event, undefined)).rejects.toThrow(/server on this computer/);
    expect(shown).toEqual([]);
  });

  it("gives null without a window to show the dialog over", async () => {
    const { chooser, shown } = setUp(LOCAL, true);
    expect(await chooser.choose(page(LOCAL).event, undefined)).toBeNull();
    expect(shown).toEqual([]);
  });
});

describe("dialogOptions", () => {
  const folders = { properties: ["openDirectory", "createDirectory"] };

  it("opens at an absolute path under 4096 characters", () => {
    expect(dialogOptions("/Users/lou")).toEqual({ ...folders, defaultPath: "/Users/lou" });
    const long = `/${"a".repeat(4094)}`;
    expect(dialogOptions(long)).toEqual({ ...folders, defaultPath: long });
  });

  it("ignores anything else: no path, a relative one, one too long, one with NUL, or not a string", () => {
    for (const start of [
      undefined,
      null,
      "",
      "code/app",
      "./app",
      `/${"a".repeat(4095)}`,
      "/a\0b",
      42,
      { path: "/a" },
    ]) {
      expect(dialogOptions(start)).toEqual(folders);
    }
  });
});

describe("FolderChooser.listen", () => {
  it("answers the preload with the origin of the server on this computer, and the pages' folder requests", async () => {
    const on = new Map<string, (event: IpcMainEvent) => void>();
    const handle = new Map<string, (event: IpcMainInvokeEvent, ...args: unknown[]) => unknown>();
    const ipc = {
      on: (channel: string, listener: (event: IpcMainEvent) => void) => on.set(channel, listener),
      handle: (channel: string, listener: (event: IpcMainInvokeEvent, ...args: unknown[]) => unknown) =>
        void handle.set(channel, listener),
    } as unknown as Pick<IpcMain, "on" | "handle">;
    const here = setUp();
    here.chooser.listen(ipc);
    const asked = { returnValue: undefined } as IpcMainEvent;
    on.get(BRIDGE_LOCAL_ORIGIN)?.(asked);
    expect(asked.returnValue).toBe(LOCAL);

    const chosen = handle.get(BRIDGE_CHOOSE_FOLDER)?.(page(LOCAL).event, "relative/path");
    await here.answer({ canceled: false, filePaths: ["/c"] });
    expect(await chosen).toBe("/c");
    expect(here.shown[0]?.options).toEqual({ properties: ["openDirectory", "createDirectory"] });

    const none = setUp(null);
    none.chooser.listen(ipc);
    on.get(BRIDGE_LOCAL_ORIGIN)?.(asked);
    expect(asked.returnValue).toBe("");
  });
});
