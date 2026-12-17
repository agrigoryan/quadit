import { describe, expect, it } from "vitest";
import { type LoginItemApp, loginItemOf, startedAtLogin } from "@/main/login-item";

/** Electron's app as each system keeps its login items: one entry per program and arguments. */
function fakeApp(wasOpenedAtLogin = false) {
  const entries = new Map<string, boolean>();
  const app: LoginItemApp = {
    getLoginItemSettings: (options) => ({
      openAtLogin: entries.get(JSON.stringify(options?.args ?? [])) ?? false,
      wasOpenedAtLogin,
    }),
    setLoginItemSettings: ({ openAtLogin, args }) => void entries.set(JSON.stringify(args ?? []), openAtLogin),
  };
  return { app, entries };
}

describe("loginItemOf", () => {
  it("is offered by the installed app on macOS and Windows only", () => {
    const { app } = fakeApp();
    expect(loginItemOf(app, "darwin", true)).not.toBeNull();
    expect(loginItemOf(app, "win32", true)).not.toBeNull();
    expect(loginItemOf(app, "linux", true)).toBeNull();
    expect(loginItemOf(app, "darwin", false)).toBeNull();
    expect(loginItemOf(app, "win32", false)).toBeNull();
  });

  it("turns the start at login on and off, and reads it back, on Windows with the switch that says so", () => {
    for (const platform of ["darwin", "win32"] as const) {
      const { app, entries } = fakeApp();
      const item = loginItemOf(app, platform, true);
      item?.set(true);
      expect(item?.get()).toBe(true);
      expect([...entries.keys()]).toEqual([platform === "win32" ? '["--at-login"]' : "[]"]);
      item?.set(false);
      expect(item?.get()).toBe(false);
    }
  });

  it("on macOS, shows on while it waits for the person to allow it in System Settings", () => {
    const app: LoginItemApp = {
      getLoginItemSettings: () => ({ openAtLogin: false, status: "requires-approval" }),
      setLoginItemSettings: () => {},
    };
    expect(loginItemOf(app, "darwin", true)?.get()).toBe(true);
  });
});

describe("startedAtLogin", () => {
  it("is what macOS says of the start, and on Windows the switch the app was registered with", () => {
    expect(startedAtLogin(fakeApp(true).app, "darwin", [])).toBe(true);
    expect(startedAtLogin(fakeApp(false).app, "darwin", ["--at-login"])).toBe(false);
    expect(startedAtLogin(fakeApp().app, "win32", ["Quadit.exe", "--at-login"])).toBe(true);
    expect(startedAtLogin(fakeApp().app, "win32", ["Quadit.exe"])).toBe(false);
    expect(startedAtLogin(fakeApp(true).app, "linux", ["--at-login"])).toBe(false);
  });
});
