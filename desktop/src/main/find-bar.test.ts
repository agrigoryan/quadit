import { EventEmitter } from "node:events";
import type { BrowserWindow, WebContents, WebContentsView } from "electron";
import { describe, expect, it } from "vitest";
import type { PageHandlers } from "@/main/app-pages";
import { barBounds, FindBars } from "@/main/find-bar";
import type { FindNews } from "@/shared/pages-api";

/** The id of the stand-in web contents that has the keys: one at a time, as in a window. */
let keys = 0;
let made = 0;

/** A web contents: what it was told, what it was asked to find, and its own events. */
class Contents extends EventEmitter {
  id = ++made;
  told: FindNews[] = [];
  finds: { text: string; forward?: boolean; findNext?: boolean }[] = [];
  stops: string[] = [];
  closed = false;
  isFocused() {
    return keys === this.id;
  }
  focus() {
    keys = this.id;
  }
  isDestroyed() {
    return this.closed;
  }
  close() {
    this.closed = true;
  }
  send(_channel: string, news: FindNews) {
    this.told.push(news);
  }
  findInPage(text: string, options: { forward?: boolean; findNext?: boolean }) {
    this.finds.push({ text, ...options });
    return this.finds.length;
  }
  stopFindInPage(action: string) {
    this.stops.push(action);
  }
}

class View {
  webContents = new Contents();
  visible = true;
  bounds = { x: 0, y: 0, width: 0, height: 0 };
  setBorderRadius() {}
  setVisible(visible: boolean) {
    this.visible = visible;
  }
  setBounds(bounds: View["bounds"]) {
    this.bounds = bounds;
  }
}

class Win extends EventEmitter {
  webContents = new Contents();
  contentView = { children: [] as View[], addChildView: (view: View) => void this.contentView.children.push(view) };
  width = 1000;
  isDestroyed() {
    return false;
  }
  isFocused() {
    return true;
  }
  getContentBounds() {
    return { x: 0, y: 0, width: this.width, height: 800 };
  }
}

/**
 * Find bars over stand-in windows: `front` is the window Find acts on (none:
 * no server's page is in front, or one has a cover over it), whose top
 * `taken` pixels are the app's.
 */
function harness() {
  let handlers: Partial<PageHandlers> = {};
  const one = new Win();
  const other = new Win();
  const place = { front: one as Win | undefined, taken: 0 };
  /** Says, as the server windows do, that the size of `win` or what is taken of its top changed. */
  let topChanged = (_win: Win) => {};
  const finds = new FindBars({
    pages: {
      answer: (given) => (handlers = { ...handlers, ...given }),
      view: () => new View() as unknown as WebContentsView,
    },
    windows: {
      pageInFront: () => place.front as unknown as BrowserWindow | undefined,
      topTaken: () => place.taken,
      onTopTaken: (listener) => (topChanged = (win) => listener(win as unknown as BrowserWindow)),
    },
  });
  const barOf = (win: Win) => win.contentView.children[0];
  /** What the bar of `win` sends, as its page would: anything, since a page's word is not to be trusted. */
  const fromBar = (win: Win | Contents, method: "find" | "closeFind", ...args: unknown[]) => {
    const sender = win instanceof Win ? barOf(win)?.webContents : win;
    (handlers[method] as (sender: WebContents, ...rest: unknown[]) => unknown)(
      sender as unknown as WebContents,
      ...args,
    );
  };
  const found = (
    win: Win,
    result: { requestId: number; activeMatchOrdinal: number; matches: number; final?: boolean },
  ) => win.webContents.emit("found-in-page", {}, { ...result, finalUpdate: result.final ?? true });
  const press = (win: Win, key: string, modifiers: { shift?: boolean; meta?: boolean; isComposing?: boolean } = {}) => {
    let prevented = false;
    win.webContents.emit(
      "before-input-event",
      { preventDefault: () => (prevented = true) },
      { type: "keyDown", key, shift: false, control: false, alt: false, meta: false, isComposing: false, ...modifiers },
    );
    return prevented;
  };
  return { finds, one, other, place, barOf, fromBar, found, press, topChanged: (win: Win) => topChanged(win) };
}

describe("FindBars", () => {
  it("opens over the window in front, in its top right corner under what the app has there, with the keys", () => {
    const { finds, one, place, barOf } = harness();
    place.taken = 44;
    finds.show();
    const bar = barOf(one);
    expect(bar?.visible).toBe(true);
    expect(bar?.bounds).toEqual(barBounds(1000, 44));
    expect(bar?.webContents.isFocused()).toBe(true);

    // Find… again: the field takes the keys with its text selected; still one bar.
    finds.show();
    expect(bar?.webContents.told.at(-1)).toEqual({ kind: "focus" });
    expect(one.contentView.children).toHaveLength(1);
  });

  it("opens nowhere when no server's page is in front, or one of the app's pages covers it", () => {
    const { finds, one, place } = harness();
    place.front = undefined;
    finds.show();
    finds.step(true);
    expect(one.contentView.children).toEqual([]);
  });

  it("searches as the text is typed, steps through the matches of the same text, and tells the latest final count", () => {
    const { finds, one, fromBar, found, barOf } = harness();
    finds.show();
    fromBar(one, "find", "le", true);
    fromBar(one, "find", "lease", true);
    fromBar(one, "find", "lease", true);
    fromBar(one, "find", "lease", false);
    expect(one.webContents.finds).toEqual([
      { text: "le", forward: true, findNext: true },
      { text: "lease", forward: true, findNext: true },
      { text: "lease", forward: true, findNext: false },
      { text: "lease", forward: false, findNext: false },
    ]);

    const told = () => barOf(one)?.webContents.told.filter((news) => news.kind === "found");
    // An older request's answer, and one that is not final yet, say nothing.
    found(one, { requestId: 3, activeMatchOrdinal: 2, matches: 12 });
    found(one, { requestId: 4, activeMatchOrdinal: 0, matches: 5, final: false });
    expect(told()).toEqual([]);
    found(one, { requestId: 4, activeMatchOrdinal: 1, matches: 12 });
    expect(told()).toEqual([{ kind: "found", text: "lease", active: 1, matches: 12 }]);
  });

  it("gives the keys back to the field when the page takes them as it shows a match", () => {
    const { finds, one, fromBar, found, barOf } = harness();
    finds.show();
    fromBar(one, "find", "l", true);
    one.webContents.focus();
    found(one, { requestId: 1, activeMatchOrdinal: 1, matches: 3 });
    expect(barOf(one)?.webContents.isFocused()).toBe(true);
  });

  it("leaves the keys where the person took them before the match came: another window, a page over this one", () => {
    const { finds, one, other, place, fromBar, found, barOf } = harness();
    finds.show();
    fromBar(one, "find", "l", true);
    other.webContents.focus();
    place.front = other;
    found(one, { requestId: 1, activeMatchOrdinal: 1, matches: 3 });
    expect(other.webContents.isFocused()).toBe(true);

    // One of the app's pages over the window: no server's page is in front, whoever has the keys.
    fromBar(one, "find", "le", true);
    one.webContents.focus();
    place.front = undefined;
    found(one, { requestId: 2, activeMatchOrdinal: 1, matches: 3 });
    expect(barOf(one)?.webContents.isFocused()).toBe(false);
  });

  it("clears the matches when the field is emptied, and says nothing of them", () => {
    const { finds, one, fromBar, barOf } = harness();
    finds.show();
    fromBar(one, "find", "lease", true);
    fromBar(one, "find", "", true);
    expect(one.webContents.finds).toHaveLength(1);
    expect(one.webContents.stops).toEqual(["clearSelection"]);
    expect(barOf(one)?.webContents.told.at(-1)).toEqual({ kind: "found", text: "", active: 0, matches: 0 });
  });

  it("takes from a bar only text of the right kind and length, and acts only on that bar's window", () => {
    const { finds, one, other, place, fromBar } = harness();
    finds.show();
    fromBar(one, "find", "x".repeat(501), true);
    fromBar(one, "find", 42, true);
    fromBar(one, "find", "lease", "yes");
    // Any other page, the window's own among them.
    fromBar(one.webContents, "find", "lease", true);
    fromBar(new Contents(), "closeFind");
    expect(one.webContents.finds).toEqual([]);

    // Each window has its own bar and text.
    place.front = other;
    finds.show();
    fromBar(other, "find", "x".repeat(500), true);
    expect(one.webContents.finds).toEqual([]);
    expect(other.webContents.finds.map((f) => f.text.length)).toEqual([500]);
  });

  it("closes on Escape in the page only while open, clearing the matches and giving the keys back to the page", () => {
    const { finds, one, fromBar, barOf, press } = harness();
    finds.show();
    fromBar(one, "find", "lease", true);
    expect(press(one, "Escape", { shift: true })).toBe(false);
    expect(press(one, "Escape", { isComposing: true })).toBe(false);
    expect(press(one, "a")).toBe(false);
    expect(press(one, "Escape")).toBe(true);
    expect(barOf(one)?.visible).toBe(false);
    expect(one.webContents.stops).toEqual(["clearSelection"]);
    expect(one.webContents.isFocused()).toBe(true);
    // Closed, the page keeps its Escape.
    expect(press(one, "Escape")).toBe(false);

    // The bar's own Escape and close button.
    finds.show();
    fromBar(one, "closeFind");
    expect(barOf(one)?.visible).toBe(false);
    expect(one.webContents.isFocused()).toBe(true);
  });

  it("Find Next opens the bar with no text yet, and with one steps on, opening the bar again where it was closed", () => {
    const { finds, one, fromBar, barOf } = harness();
    finds.step(true);
    expect(barOf(one)?.visible).toBe(true);
    expect(one.webContents.finds).toEqual([]);

    fromBar(one, "find", "lease", true);
    finds.step(true);
    fromBar(one, "closeFind");
    // A new search: closing ended the one before.
    finds.step(false);
    expect(barOf(one)?.visible).toBe(true);
    expect(one.webContents.finds.slice(1)).toEqual([
      { text: "lease", forward: true, findNext: false },
      { text: "lease", forward: false, findNext: true },
    ]);
  });

  it("finds its text again when opened again", () => {
    const { finds, one, fromBar } = harness();
    finds.show();
    fromBar(one, "find", "lease", true);
    fromBar(one, "closeFind");
    finds.show();
    expect(one.webContents.finds.at(-1)).toEqual({ text: "lease", forward: true, findNext: true });
  });

  it("keeps its corner as the window's size or top changes, and goes when it hides or its page loads another document", () => {
    const { finds, one, other, barOf, place, topChanged } = harness();
    finds.show();
    one.width = 600;
    place.taken = 52;
    // A window with no bar is nothing to it.
    topChanged(other);
    topChanged(one);
    expect(barOf(one)?.bounds).toEqual(barBounds(600, 52));

    one.webContents.emit("did-navigate-in-page");
    expect(barOf(one)?.visible).toBe(true);
    one.webContents.emit("did-navigate");
    expect(barOf(one)?.visible).toBe(false);

    finds.show();
    one.emit("hide");
    expect(barOf(one)?.visible).toBe(false);
    expect(one.webContents.stops).toEqual(["clearSelection", "clearSelection"]);

    one.emit("closed");
    expect(barOf(one)?.webContents.isDestroyed()).toBe(true);
  });
});

describe("barBounds", () => {
  it("sits in the top right corner, under what is taken, a little in", () => {
    expect(barBounds(1000, 0)).toEqual({ x: 612, y: 8, width: 380, height: 44 });
    expect(barBounds(1000, 44)).toEqual({ x: 612, y: 52, width: 380, height: 44 });
  });

  it("narrows to fit a narrow window", () => {
    expect(barBounds(300, 0)).toEqual({ x: 8, y: 8, width: 284, height: 44 });
  });
});
