// The first run (desktop contract §10): from the first launch to the
// workspace, in one window. Its page (src/pages/first-run.html) is laid over
// a server window (ServerWindows.cover): the window made for the server
// about to be added, or, when the server on this computer is in the list
// with its set-up unfinished, that server's own. It is Welcome: "Set up on
// this computer" with the person's name (the server list does the work:
// server-list.ts, setUpHere), whose workspace (one set up before, whose data
// was kept, re-added or restored under the app: its own start) then loads
// under the page, which goes; or "Connect to a server instead", whose window
// that one becomes, on its sign-in page. Ended, by the page or by closing its
// window, it is over for good: the app no longer starts with it (settings:
// setupDone), and it comes back only when the person asks ("Set Up on This
// Computer…").
//
// Each showing is one run, which owns what it began: work a run started that
// finishes after it ended (its window closed, a newer run shown) shows no
// window and ends nothing.
//
// The page is an app page in a view of its own, in the app's session: it gets
// the pages API and never the bridge, and the server's page under it, in its
// own web contents and partition, never gets the pages API.

import type { WebContentsView } from "electron";
import type { AppPages } from "@/main/app-pages";
import type { ServerList } from "@/main/server-list";
import type { ServerWindows } from "@/main/server-windows";
import type { ServerStore } from "@/main/servers";
import type { Settings } from "@/main/settings";
import type { AddResult, Refused } from "@/shared/pages-api";

export interface FirstRunParts {
  pages: Pick<AppPages, "answer" | "view">;
  settings: Pick<Settings, "get" | "change">;
  store: Pick<ServerStore, "list">;
  /** The full name of the person's account on this computer (account-name.ts). */
  accountName(): Promise<string>;
  list: Pick<ServerList, "setUpHere" | "add" | "localServer">;
  windows: Pick<ServerWindows, "cover" | "uncover" | "showAfresh">;
}

/** One showing of the first run. */
interface Run {
  view: WebContentsView;
  /** The id a server added in this run takes, to take the window made for it; null over an existing server's window. */
  donor: string | null;
}

const OVER: Refused = { ok: false, error: "The first run is over: set Quadit up from the menu." };

export class FirstRun {
  private run: Run | undefined;

  constructor(private parts: FirstRunParts) {
    parts.pages.answer({
      showWelcome: () => this.show(),
      accountName: () => parts.accountName(),
      setUpHere: (_sender, name) => this.setUpHere(typeof name === "string" ? name : ""),
      connectServer: (_sender, address, allowInsecure) => this.connectServer(String(address), allowInsecure === true),
      endFirstRun: () => this.end(),
    });
  }

  /** Whether the app starts with the first run: on its very first start (no server yet). */
  due(): boolean {
    const { settings, store } = this.parts;
    return !settings.get().setupDone && store.list().length === 0;
  }

  /** Shows the first run, or brings its window to the front when it is running. */
  show() {
    const { pages, windows, list } = this.parts;
    if (this.run) {
      windows.cover(this.run.view, null, () => this.closed(this.run));
      return;
    }
    const view = pages.view("first-run.html");
    const run: Run = { view, donor: null };
    this.run = run;
    // Over the window of the server on this computer when it is in the list (its set-up unfinished), else over a
    // window made for the server the person is about to set up or add.
    const covered = windows.cover(view, list.localServer()?.id ?? null, () => this.closed(run));
    // Not laid (that window holds another page of the app's): the first run is not shown, and not over either.
    if (!covered) {
      this.run = undefined;
      windows.uncover(view);
      return;
    }
    run.donor = covered.donor;
  }

  /**
   * Sets Quadit up on this computer in the first run's window: its workspace
   * loads under the page (a new install's, or the start of one set up
   * before), and the first run is over once the page has gone.
   */
  private async setUpHere(name: string): Promise<{ ok: true } | Refused> {
    const run = this.run;
    if (!run) return OVER;
    const done = await this.parts.list.setUpHere(name, run.donor ?? undefined);
    // Done for good whatever happened meanwhile; shown only to the run that asked.
    if (!done.ok) return done;
    if (this.run !== run) return OVER;
    const path = done.workspace === null ? "/" : `/${encodeURIComponent(done.workspace)}`;
    this.parts.windows.showAfresh(done.serverId, path);
    return { ok: true };
  }

  /** Adds a server elsewhere, whose window the first run's becomes, on its sign-in page: the first run is over. */
  private async connectServer(address: string, allowInsecure: boolean): Promise<AddResult> {
    const run = this.run;
    if (!run) return OVER;
    const added = await this.parts.list.add(address, "", allowInsecure, run.donor ?? undefined);
    if (added.ok) this.closed(run);
    return added;
  }

  /** The first run is over (the page went, or its window closed): its page goes, the window under it stays. */
  private end() {
    this.closed(this.run);
  }

  /** Ends `run` when it is still the one shown: the app no longer starts with it. */
  private closed(run: Run | undefined) {
    if (!run || this.run !== run) return;
    this.run = undefined;
    this.parts.windows.uncover(run.view);
    this.parts.settings.change({ setupDone: true });
  }
}
