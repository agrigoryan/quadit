import { describe, expect, it } from "vitest";
import { secondStart, windowsToReopen } from "@/main/launch";

const APP = ["/Applications/Quadit.app/Contents/MacOS/Quadit"];

describe("secondStart", () => {
  it("hands a link on", () => {
    expect(secondStart([...APP, "quadit://open?server=x&path=/"], { windowShown: true })).toEqual({
      kind: "link",
      link: "quadit://open?server=x&path=/",
    });
  });

  it("started again by the person, shows the server list when no window is on screen, and else nothing", () => {
    expect(secondStart(APP, { windowShown: false })).toEqual({ kind: "list" });
    expect(secondStart(APP, { windowShown: true })).toEqual({ kind: "nothing" });
  });
});

describe("windowsToReopen", () => {
  it("gives the servers that were open when the app last had windows", () => {
    expect(
      windowsToReopen([
        { id: "a", open: true },
        { id: "b", open: false },
        { id: "c", open: true },
      ]),
    ).toEqual(["a", "c"]);
  });

  it("gives the only server when none was open: opening the app shows the workspace, not the list", () => {
    expect(windowsToReopen([{ id: "a", open: false }])).toEqual(["a"]);
  });

  it("gives none with several servers and none open, or with no server: the list is shown", () => {
    expect(
      windowsToReopen([
        { id: "a", open: false },
        { id: "b", open: false },
      ]),
    ).toEqual([]);
    expect(windowsToReopen([])).toEqual([]);
  });
});
