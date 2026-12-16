import { closeSync, mkdtempSync, statSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { describe, expect, it } from "vitest";
import { appendLogLine, openLog } from "@/main/child-log";

describe.skipIf(process.platform === "win32")("a program's log", () => {
  it("is the owner's alone, a log made earlier with looser permissions too", () => {
    const file = join(mkdtempSync(join(tmpdir(), "quadit-desktop-log-")), "runner.log");
    writeFileSync(file, "an older version's line\n", { mode: 0o644 });
    expect(statSync(file).mode & 0o777).toBe(0o644);
    closeSync(openLog(file));
    expect(statSync(file).mode & 0o777).toBe(0o600);

    const other = join(mkdtempSync(join(tmpdir(), "quadit-desktop-log-")), "runner.log");
    writeFileSync(other, "", { mode: 0o644 });
    appendLogLine(other, "It could not be started");
    expect(statSync(other).mode & 0o777).toBe(0o600);
  });
});
