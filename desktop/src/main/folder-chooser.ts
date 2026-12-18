// The system's folder dialog for the pages of the server on this computer
// (the bridge's chooseFolder: shared/bridge.ts). That server is on this
// computer, so a folder chosen here is one it can use (a repository for its
// agents, say); a server elsewhere could not, and its pages never get it.
//
//   - Only a page of the server on this computer, in its window's main
//     frame, is answered: the frame's address is checked here, whatever the
//     preload gave it. Any other sender is refused.
//   - Where the dialog opens is the page's to suggest: taken only when it is
//     an absolute path under 4096 characters, else the system chooses.
//   - The dialog is the system's own, modal to the page's window (its keys
//     and screen reader as everywhere else); one at a time in each window:
//     asked again while it is open, the answer is null.
//   - The answer is the folder chosen, or null when the person cancels.

import { isAbsolute } from "node:path";
import type {
  BrowserWindow,
  IpcMain,
  IpcMainEvent,
  IpcMainInvokeEvent,
  OpenDialogOptions,
  OpenDialogReturnValue,
  WebContents,
} from "electron";
import { isOwnPage } from "@/main/origins";
import { BRIDGE_CHOOSE_FOLDER, BRIDGE_LOCAL_ORIGIN, folderStartOf } from "@/shared/bridge";

export interface FolderChooserParts {
  /** The origin of the server on this computer while it is in the list; null otherwise. */
  localOrigin(): string | null;
  /** The window a page is in (BrowserWindow.fromWebContents). */
  windowOf(contents: WebContents): BrowserWindow | null;
  /** The system's dialog, modal to `win` (dialog.showOpenDialog). */
  showOpenDialog(win: BrowserWindow, options: OpenDialogOptions): Promise<OpenDialogReturnValue>;
}

export class FolderChooser {
  /** The windows with the dialog open over them. */
  private open = new WeakSet<BrowserWindow>();

  constructor(private parts: FolderChooserParts) {}

  /** Answers the preload (BRIDGE_LOCAL_ORIGIN) and its pages (BRIDGE_CHOOSE_FOLDER). */
  listen(ipc: Pick<IpcMain, "on" | "handle">) {
    ipc.on(BRIDGE_LOCAL_ORIGIN, (event: IpcMainEvent) => {
      event.returnValue = this.parts.localOrigin() ?? "";
    });
    ipc.handle(BRIDGE_CHOOSE_FOLDER, (event: IpcMainInvokeEvent, start: unknown) => this.choose(event, start));
  }

  /**
   * The folder the person chooses in the dialog over the sender's window,
   * opening at `start` when it is a path the app takes; null when they
   * cancel, or the dialog is open there already. Throws for a sender that
   * is not a page of the server on this computer.
   */
  async choose(event: Pick<IpcMainInvokeEvent, "sender" | "senderFrame">, start: unknown): Promise<string | null> {
    if (!this.fromLocal(event)) throw new Error("Only the pages of the server on this computer may choose a folder.");
    const win = this.parts.windowOf(event.sender);
    if (!win || this.open.has(win)) return null;
    this.open.add(win);
    try {
      const { canceled, filePaths } = await this.parts.showOpenDialog(win, dialogOptions(start));
      return canceled ? null : (filePaths[0] ?? null);
    } finally {
      this.open.delete(win);
    }
  }

  /** Whether `event` came from the main frame of a page of the server on this computer. */
  private fromLocal(event: Pick<IpcMainInvokeEvent, "sender" | "senderFrame">): boolean {
    const origin = this.parts.localOrigin();
    const frame = event.senderFrame;
    if (!origin || !frame || frame !== event.sender.mainFrame) return false;
    return isOwnPage(frame.url, origin);
  }
}

/** The dialog's options: folders, which it may make; opening at `start` only when it is an absolute path the app takes. */
export function dialogOptions(start: unknown): OpenDialogOptions {
  const path = folderStartOf(start);
  return {
    properties: ["openDirectory", "createDirectory"],
    ...(path !== undefined && isAbsolute(path) ? { defaultPath: path } : {}),
  };
}
