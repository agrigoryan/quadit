import { describe, expect, it } from "vitest";
import { stopForExit } from "@/main/exit-stop";

describe("stopForExit", () => {
  it("stops each thing once, however many ways the app exits", () => {
    const stopped: string[] = [];
    const exit = stopForExit([() => stopped.push("server"), () => stopped.push("another")]);
    exit(); // the system shuts down
    exit(); // a Windows session ends
    exit(); // will-quit
    expect(stopped).toEqual(["server", "another"]);
  });
});
