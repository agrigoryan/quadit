// The shapes a page and the desktop app pass each other are written twice,
// here and in the app (desktop/src/shared/bridge.ts), as the two are built
// apart. Those of its agents are held the same: a field one side adds or
// renames and the other does not fails here.

import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { describe, expect, it } from "vitest";

const read = (relative: string) => readFileSync(fileURLToPath(new URL(relative, import.meta.url)), "utf8");

/** An exported interface's fields, without its comments or layout. */
function fieldsOf(source: string, name: string): string {
  const start = source.indexOf(`export interface ${name} {`);
  if (start < 0) return `no interface ${name}`;
  const body = source.slice(start, source.indexOf("\n}", start) + 2);
  return body
    .replace(/\/\*[\s\S]*?\*\//g, "")
    .replace(/\/\/.*$/gm, "")
    .replace(/\s+/g, " ")
    .trim();
}

describe("the shapes of the desktop app's agents", () => {
  const web = read("./desktop.ts");
  const app = read("../../../desktop/src/shared/bridge.ts");
  for (const name of ["ConnectFocus", "LocalAgent"])
    it(`${name} is the app's`, () => {
      expect(fieldsOf(web, name)).toBe(fieldsOf(app, name));
    });
});
