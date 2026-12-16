// The registry itself, on Windows only.

import { describe, expect, it } from "vitest";
import { systemPath } from "@/main/windows-environment";

const onWindows = describe.runIf(process.platform === "win32");
/** Each step starts Windows PowerShell, which takes a moment, more the first time. */
const SLOW = { timeout: 60_000 };

onWindows("the PATH a program started now gets", SLOW, () => {
  it("is the machine's and the person's, expanded", async () => {
    const path = (await systemPath()).toLowerCase().split(";");
    const system32 = `${process.env.SystemRoot ?? "C:\\Windows"}\\system32`.toLowerCase();
    expect(path).toContain(system32);
    expect(path.some((folder) => folder.includes("%"))).toBe(false);
  });
});
