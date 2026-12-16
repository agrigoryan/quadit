import { chmodSync, mkdtempSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { describe, expect, it } from "vitest";
import { loginsFolder } from "@/main/quadit-cli";

/** These tests need a POSIX shell and file modes. */
const posixOnly = describe.skipIf(process.platform === "win32");

/** A folder holding a quadit that says its login is `said`. */
function quaditSaying(said: string): string {
  const dir = mkdtempSync(join(tmpdir(), "quadit-desktop-cli-"));
  writeFileSync(join(dir, "quadit"), `#!/bin/sh\n[ "$*" = "login --path" ] || exit 2\necho "${said}"\n`);
  chmodSync(join(dir, "quadit"), 0o755);
  return dir;
}

posixOnly("loginsFolder", () => {
  it("asks the quadit on the login shell's PATH before the app's own", async () => {
    const onPath = quaditSaying("/home/ann/.config/quadit/config.json");
    const bundled = join(quaditSaying("/elsewhere/config.json"), "quadit");
    expect(await loginsFolder(bundled, `relative:${onPath}`, process.platform)).toBe("/home/ann/.config/quadit");
  });

  it("asks the app's own without one on the PATH, and is none without either", async () => {
    const bundled = join(quaditSaying("/home/ann/.config/quadit/config.json"), "quadit");
    expect(await loginsFolder(bundled, "/nowhere", process.platform)).toBe("/home/ann/.config/quadit");
    expect(await loginsFolder(null, "/nowhere", process.platform)).toBeNull();
  });

  it("never hands the quadit it asks the app's own QUADIT_ settings (the person's own servers' among them)", async () => {
    const dir = quaditSaying("/${QUADIT_CONFIG:-none}/${QUADIT_TOKEN:-none}/config.json");
    process.env.QUADIT_CONFIG = "theirs";
    process.env.QUADIT_TOKEN = "qd_person";
    try {
      expect(await loginsFolder(null, dir, process.platform)).toBe("/none/none");
    } finally {
      delete process.env.QUADIT_CONFIG;
      delete process.env.QUADIT_TOKEN;
    }
  });
});
