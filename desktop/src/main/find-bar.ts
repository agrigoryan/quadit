// Find on the page (Edit → Find…, Find Next, Find Previous), as a browser's
// find bar does it: the app's own page (src/pages/find-bar.html) in a view
// laid over the top right corner of the server window in front, searching
// that window's page with Chromium's find (webContents.findInPage). The bar
// is a web contents of its own on purpose: in the page's, the page's find
// would find the bar's own text too.
//
// One bar per window, made the first time Find is asked there and kept,
// hidden, with its own text, while it is away. It sits under what the app
// lays along the window's top (the strip of a window without a title bar,
// the sign-in bar: ServerWindows.topTaken), keeps its corner as the window
// is resized, and goes, its matches cleared, when the window hides or its
// page loads another document. A window with one of the app's pages over it
// (cover, or the page that says it could not be loaded) gets none.
//
// Escape closes it from the page as well as from the bar, but only while it
// is open: otherwise the page keeps its Escape. What the bar sends is checked
// like anything a page sends, and acts only on the window that bar is in.

import type { BrowserWindow, Event, Input, Rectangle, Result, WebContents, WebContentsView } from "electron";
import type { AppPages } from "@/main/app-pages";
import type { ServerWindows } from "@/main/server-windows";
import { FIND_TEXT_MAX, type FindNews, PAGES_FIND } from "@/shared/pages-api";

const WIDTH = 380;
const HEIGHT = 44;
/** Its distance from the window's right edge and from what is above it. */
const MARGIN = 8;
const RADIUS = 8;

export interface FindBarParts {
  pages: Pick<AppPages, "answer" | "view">;
  windows: Pick<ServerWindows, "pageInFront" | "topTaken" | "onTopTaken">;
}

/** A window's find bar and where its search stands. */
interface Bar {
  win: BrowserWindow;
  view: WebContentsView;
  open: boolean;
  /** The text last searched for; "" for none. */
  text: string;
  /** Whether the page holds a search of `text`, which Find Next steps through; none once the bar closes. */
  searching: boolean;
  /** The id of the page's latest find request: what comes of an older one is stale. */
  request: number;
  /** Whether the keys are to stay in the bar's field through the latest request. */
  keepKeys: boolean;
  /** Closes the bar on Escape pressed in the page; listened to only while the bar is open. */
  escape: (event: Event, input: Input) => void;
}

export class FindBars {
  private bars = new Map<BrowserWindow, Bar>();

  constructor(private parts: FindBarParts) {
    parts.pages.answer({
      // Typed in the bar, or its Enter and arrows: the person is in the field, which keeps the keys.
      find: (sender, text, forward) => {
        const bar = this.barOf(sender);
        if (bar?.open && typeof text === "string" && text.length <= FIND_TEXT_MAX && typeof forward === "boolean")
          this.search(bar, text, forward, true);
      },
      closeFind: (sender) => {
        const bar = this.barOf(sender);
        if (bar) this.close(bar);
      },
    });
    // The window was resized, or the sign-in bar came or went.
    parts.windows.onTopTaken((win) => {
      const bar = this.bars.get(win);
      if (bar) this.place(bar);
    });
  }

  /** Find…: opens the bar over the window in front, or, open already, gives it the keys with its text selected. */
  show() {
    const win = this.parts.windows.pageInFront();
    if (!win) return;
    const bar = this.bars.get(win) ?? this.make(win);
    if (!bar.open) {
      this.reveal(bar);
      // Its text from before is found again, as the bar shows it.
      if (bar.text) this.search(bar, bar.text, true, true);
    }
    bar.view.webContents.focus();
    this.tell(bar, { kind: "focus" });
  }

  /**
   * Find Next and Find Previous: the match after (`forward`) or before the
   * one shown, of the text last searched for in the window in front, the bar
   * shown again if it was closed. With no text yet, Find….
   */
  step(forward: boolean) {
    const win = this.parts.windows.pageInFront();
    const bar = win && this.bars.get(win);
    if (!bar?.text) {
      this.show();
      return;
    }
    if (!bar.open) this.reveal(bar);
    this.search(bar, bar.text, forward, bar.view.webContents.isFocused());
  }

  private make(win: BrowserWindow): Bar {
    const view = this.parts.pages.view("find-bar.html");
    view.setBorderRadius(RADIUS);
    view.setVisible(false);
    win.contentView.addChildView(view);
    const bar: Bar = {
      win,
      view,
      open: false,
      text: "",
      searching: false,
      request: 0,
      keepKeys: false,
      escape: (event, input) => {
        // An Escape that ends an input method's composing is the page's.
        if (input.type !== "keyDown" || input.key !== "Escape" || input.isComposing) return;
        if (input.shift || input.control || input.alt || input.meta) return;
        // One Escape closes one thing: the page does not get it too.
        event.preventDefault();
        this.close(bar);
      },
    };
    this.bars.set(win, bar);
    const page = win.webContents;
    page.on("found-in-page", (_event, result) => this.found(bar, result));
    // Another document: the matches went with the one before. A move within the document keeps them, and the bar.
    page.on("did-navigate", () => this.close(bar));
    win.on("hide", () => this.close(bar));
    win.on("closed", () => {
      this.bars.delete(win);
      if (!view.webContents.isDestroyed()) view.webContents.close();
    });
    return bar;
  }

  private reveal(bar: Bar) {
    bar.open = true;
    this.place(bar);
    bar.view.setVisible(true);
    bar.win.webContents.on("before-input-event", bar.escape);
  }

  /** Takes the bar away, the page's matches cleared, and the keys back on the page when its window has them. */
  private close(bar: Bar) {
    if (!bar.open) return;
    bar.open = false;
    bar.view.setVisible(false);
    this.stop(bar);
    if (bar.win.isDestroyed()) return;
    bar.win.webContents.off("before-input-event", bar.escape);
    if (bar.win.isFocused()) bar.win.webContents.focus();
  }

  /** Searches the page for `text`: the next match of the search under way when it is the same text, else a new search. */
  private search(bar: Bar, text: string, forward: boolean, keepKeys: boolean) {
    if (!text) {
      this.stop(bar);
      bar.text = "";
      this.tell(bar, { kind: "found", text: "", active: 0, matches: 0 });
      return;
    }
    const again = bar.searching && text === bar.text;
    bar.text = text;
    bar.searching = true;
    bar.keepKeys = keepKeys;
    // Electron's findNext is true to start a new search, false to step through the one under way.
    bar.request = bar.win.webContents.findInPage(text, { forward, findNext: !again });
  }

  private stop(bar: Bar) {
    bar.searching = false;
    if (!bar.win.isDestroyed()) bar.win.webContents.stopFindInPage("clearSelection");
  }

  /** What the page found for the latest request: the count to the bar. */
  private found(bar: Bar, result: Result) {
    if (!bar.open || !bar.searching || result.requestId !== bar.request || !result.finalUpdate) return;
    // The page may take the keys as it shows a match: typing goes on in the field. Keys the person
    // took elsewhere meanwhile (another window, a page of the app's over this one) stay there.
    const pageTookKeys = bar.win.webContents.isFocused() && this.parts.windows.pageInFront() === bar.win;
    if (bar.keepKeys && pageTookKeys) bar.view.webContents.focus();
    this.tell(bar, { kind: "found", text: bar.text, active: result.activeMatchOrdinal, matches: result.matches });
  }

  private place(bar: Bar) {
    if (!bar.open || bar.win.isDestroyed()) return;
    bar.view.setBounds(barBounds(bar.win.getContentBounds().width, this.parts.windows.topTaken(bar.win)));
  }

  /** The bar whose page is `sender`: a bar's ask acts on its own window only. */
  private barOf(sender: WebContents): Bar | undefined {
    for (const bar of this.bars.values()) if (bar.view.webContents === sender) return bar;
    return undefined;
  }

  private tell(bar: Bar, news: FindNews) {
    if (!bar.view.webContents.isDestroyed()) bar.view.webContents.send(PAGES_FIND, news);
  }
}

/** Where the find bar sits in a window whose content is `width` wide and whose top `top` pixels are taken: its top right corner. */
export function barBounds(width: number, top: number): Rectangle {
  const wide = Math.max(0, Math.min(WIDTH, width - 2 * MARGIN));
  return { x: width - wide - MARGIN, y: top + MARGIN, width: wide, height: HEIGHT };
}
