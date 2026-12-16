import type { MenuItemConstructorOptions } from "electron";
import { describe, expect, it, vi } from "vitest";
import { menuTemplate, type MenuState } from "@/main/menu";

/**
 * The modifier keys the web app takes for itself (web/src: useHotkeys and the
 * editors), in Electron's accelerator words. None may be a menu item's key.
 */
const PAGE_KEYS = [
  "CmdOrCtrl+K",
  "CmdOrCtrl+[",
  "CmdOrCtrl+]",
  "CmdOrCtrl+.",
  "CmdOrCtrl+Shift+.",
  "CmdOrCtrl+Alt+P",
  "CmdOrCtrl+Backspace",
  "CmdOrCtrl+Delete",
  "CmdOrCtrl+B",
  "CmdOrCtrl+I",
  "CmdOrCtrl+Shift+,",
  "CmdOrCtrl+Shift+O",
  "CmdOrCtrl+Shift+Up",
  "CmdOrCtrl+Shift+Down",
];

const state = (platform: NodeJS.Platform, extra: Partial<MenuState> = {}): MenuState => ({
  appName: "Quadit",
  platform,
  dev: false,
  servers: [
    { id: "a", name: "Work", focused: true },
    { id: "b", name: "Home", focused: false },
  ],
  serverInFront: true,
  update: null,
  local: null,
  openAtLogin: null,
  ...extra,
});

const noop = () => {};
const actions = {
  showServerList: noop,
  showSetup: noop,
  quickCapture: noop,
  togglePanel: noop,
  openServer: noop,
  signInInFront: noop,
  find: noop,
  findAgain: noop,
  openUpdate: noop,
  openWebsite: noop,
  reportIssue: noop,
  showWelcome: noop,
  controlLocalServer: noop,
  showLocalServerFiles: noop,
  setOpenAtLogin: noop,
};

function items(template: MenuItemConstructorOptions[]): MenuItemConstructorOptions[] {
  return template.flatMap((item) => [item, ...(Array.isArray(item.submenu) ? items(item.submenu) : [])]);
}

/** A key written one canonical way, so "CommandOrControl+k" and "CmdOrCtrl+K" compare equal. */
function canonical(accelerator: string): string {
  return accelerator
    .split("+")
    .map((part) =>
      part
        .toLowerCase()
        .replace(/^commandorcontrol$/, "cmdorctrl")
        .replace(/^option$/, "alt"),
    )
    .sort()
    .join("+");
}

describe("menuTemplate", () => {
  it("binds none of the web app's keys", () => {
    for (const platform of ["darwin", "win32", "linux"] as const) {
      const bound = items(menuTemplate(state(platform, { dev: true }), actions)).flatMap((item) =>
        item.accelerator ? [canonical(String(item.accelerator))] : [],
      );
      for (const key of PAGE_KEYS) expect(bound, `${platform} ${key}`).not.toContain(canonical(key));
    }
  });

  it("has the standard macOS menus, with Edit roles so text fields can copy and paste", () => {
    const template = menuTemplate(state("darwin"), actions);
    expect(template.map((menu) => menu.label ?? menu.role)).toEqual([
      "Quadit",
      "File",
      "Edit",
      "View",
      "Window",
      "help",
    ]);
    const roles = items(template).map((item) => item.role);
    for (const role of [
      "undo",
      "redo",
      "cut",
      "copy",
      "paste",
      "selectAll",
      "quit",
      "hide",
      "close",
      "minimize",
      "front",
    ]) {
      expect(roles).toContain(role);
    }
  });

  it("offers developer tools only when run from source", () => {
    const roles = (dev: boolean) => items(menuTemplate(state("darwin", { dev }), actions)).map((item) => item.role);
    expect(roles(false)).not.toContain("toggleDevTools");
    expect(roles(true)).toContain("toggleDevTools");
  });

  it("lists the servers in the Window menu with Cmd+1, Cmd+2…, the one in front checked", () => {
    const windowMenu = menuTemplate(state("darwin"), actions).find((menu) => menu.label === "Window");
    const submenu = Array.isArray(windowMenu?.submenu) ? windowMenu.submenu : [];
    const servers = submenu.filter((item) => item.type === "checkbox");
    expect(servers.map((item) => [item.label, item.accelerator, item.checked])).toEqual([
      ["Work", "CmdOrCtrl+1", true],
      ["Home", "CmdOrCtrl+2", false],
    ]);
  });

  it("shows an available update in the app menu", () => {
    const labels = items(
      menuTemplate(state("darwin", { update: { version: "0.2.0", url: "https://x" } }), actions),
    ).map((item) => item.label);
    expect(labels).toContain("Quadit 0.2.0 Is Available…");
  });

  it("offers to set Quadit up on this computer only where the app can and has not, through Welcome", () => {
    const welcome = vi.fn();
    const all = (local: MenuState["local"]) =>
      items(menuTemplate(state("linux", { local }), { ...actions, showWelcome: welcome }));
    const labels = (local: MenuState["local"]) => all(local).map((item) => item.label);
    expect(labels(null)).not.toContain("Set Up on This Computer…");
    expect(labels({ setUp: false, state: "stopped" })).toContain("Set Up on This Computer…");
    expect(labels({ setUp: true, state: "running" })).not.toContain("Set Up on This Computer…");

    all({ setUp: false, state: "stopped" })
      .find((item) => item.id === "set-up-here")
      ?.click?.({} as never, undefined, {});
    expect(welcome).toHaveBeenCalledOnce();
    // The checklist stays in the menu.
    expect(labels(null)).toContain("Set Up Quadit…");
  });

  it("has the server on this computer's state and controls, each where it makes sense", () => {
    const control = vi.fn();
    const local = (kind: "stopped" | "starting" | "running" | "failed") => {
      const all = items(
        menuTemplate(state("darwin", { local: { setUp: true, state: kind } }), {
          ...actions,
          controlLocalServer: control,
        }),
      );
      const submenu = all.find((item) => item.id === "local")?.submenu;
      return Array.isArray(submenu) ? submenu : [];
    };
    const enabled = (menu: MenuItemConstructorOptions[]) =>
      menu.filter((item) => item.id?.startsWith("local-") && item.enabled !== false).map((item) => item.label);

    expect(local("running")[0]).toMatchObject({ label: "Running", enabled: false });
    expect(enabled(local("running"))).toEqual(["Stop", "Restart", "Show Data Folder", "Show Log"]);
    expect(enabled(local("starting"))).toEqual(["Stop", "Show Data Folder", "Show Log"]);
    expect(enabled(local("stopped"))).toEqual(["Start", "Show Data Folder", "Show Log"]);
    expect(enabled(local("failed"))).toEqual(["Start", "Show Data Folder", "Show Log"]);

    local("running")
      .find((item) => item.label === "Restart")
      ?.click?.({} as never, undefined, {});
    expect(control).toHaveBeenCalledWith("restart");
  });

  it("offers to start the app at login beside Set Up, with or without a server on this computer, where the app can", () => {
    const setOpenAtLogin = vi.fn();
    const loginItem = (platform: NodeJS.Platform, openAtLogin: boolean | null) =>
      items(menuTemplate(state(platform, { openAtLogin }), { ...actions, setOpenAtLogin })).find(
        (item) => item.id === "login-item",
      );
    expect(loginItem("darwin", null)).toBeUndefined();
    expect(loginItem("darwin", false)).toMatchObject({ label: "Start Quadit When I Log In", checked: false });
    expect(loginItem("win32", true)).toMatchObject({ type: "checkbox", checked: true });
    loginItem("win32", true)?.click?.({} as never, undefined, {});
    expect(setOpenAtLogin).toHaveBeenCalledWith(false);
  });

  it("has Find, Find Next and Find Previous in Edit with a browser's keys, for a server's window in front only", () => {
    const find = vi.fn();
    const findAgain = vi.fn();
    const edit = (serverInFront: boolean) => {
      const menu = menuTemplate(state("win32", { serverInFront }), { ...actions, find, findAgain }).find(
        (item) => item.label === "Edit",
      );
      return Array.isArray(menu?.submenu) ? menu.submenu : [];
    };
    const items = edit(true);
    const at = items.findIndex((item) => item.id === "find");
    expect(items[at - 1]?.type).toBe("separator");
    expect(items.slice(at).map((item) => [item.label, item.accelerator, item.enabled])).toEqual([
      ["Find…", "CmdOrCtrl+F", true],
      ["Find Next", "CmdOrCtrl+G", true],
      ["Find Previous", "Shift+CmdOrCtrl+G", true],
    ]);
    expect(
      edit(false)
        .filter((item) => item.id?.startsWith("find"))
        .map((item) => item.enabled),
    ).toEqual([false, false, false]);

    for (const item of items.slice(at)) item.click?.({} as never, undefined, {});
    expect(find).toHaveBeenCalledOnce();
    expect(findAgain.mock.calls).toEqual([[true], [false]]);
  });
});
