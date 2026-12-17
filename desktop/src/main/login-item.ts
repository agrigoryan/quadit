// Starting the app when the person logs in: offered by the installed app
// on macOS and Windows (run from source it would start the bare Electron;
// Linux desktops have no one way to do it). It is the app that starts, not
// one of its servers: the server on this computer and the agents on it run
// while the app does. A start at login opens no window. macOS says itself
// that a start was one; on Windows the app is registered to start with a
// switch of its own, which says so.

/** What the switch needs of Electron's app. */
export interface LoginItemApp {
  getLoginItemSettings(options?: { args?: string[] }): {
    openAtLogin: boolean;
    wasOpenedAtLogin?: boolean;
    /** macOS 13 and later: "requires-approval" while it waits for the person in System Settings. */
    status?: string;
  };
  setLoginItemSettings(settings: { openAtLogin: boolean; args?: string[] }): void;
}

/** Whether the app starts at login, and the switch. */
export interface LoginItem {
  get(): boolean;
  set(on: boolean): void;
}

/** The switch the app is started with at login on Windows. */
const AT_LOGIN = "--at-login";

/** The app's start at login where it is offered (`platform`, an installed app: `packaged`); null elsewhere. */
export function loginItemOf(app: LoginItemApp, platform: NodeJS.Platform, packaged: boolean): LoginItem | null {
  if (!packaged) return null;
  if (platform === "darwin")
    return {
      // Turned on, but waiting for the person to allow it in System Settings (Login Items): shown on, as asked.
      get: () => {
        const item = app.getLoginItemSettings();
        return item.openAtLogin || item.status === "requires-approval";
      },
      set: (on) => app.setLoginItemSettings({ openAtLogin: on }),
    };
  // Windows keeps one entry per program and arguments: it is read with the arguments it was made with.
  if (platform === "win32")
    return {
      get: () => app.getLoginItemSettings({ args: [AT_LOGIN] }).openAtLogin,
      set: (on) => app.setLoginItemSettings({ openAtLogin: on, args: [AT_LOGIN] }),
    };
  return null;
}

/** Whether this start of the app, with the arguments `argv`, is its start at login. */
export function startedAtLogin(app: LoginItemApp, platform: NodeJS.Platform, argv: readonly string[]): boolean {
  if (platform === "darwin") return app.getLoginItemSettings().wasOpenedAtLogin === true;
  return platform === "win32" && argv.includes(AT_LOGIN);
}
