import { describe, expect, it } from "vitest";
import { developmentQuadit, withoutQuadit, withPath } from "@/main/child-env";

describe("withoutQuadit and withPath", () => {
  it("takes out every Quadit setting, on Windows whatever its case, as Windows reads the names", () => {
    const env = { Quadit_Token: "t", QUADIT_URL: "u", quadit_config: "c", HOME: "/h" };
    expect(withoutQuadit(env, "win32")).toEqual({ HOME: "/h" });
    // Elsewhere a name is its case: only QUADIT_ names are Quadit's.
    expect(withoutQuadit(env, "linux")).toEqual({ Quadit_Token: "t", quadit_config: "c", HOME: "/h" });
  });

  it("gives one PATH, on Windows every other spelling of it taken out, as Windows keeps it as Path", () => {
    const env = { Path: "C:\\Windows", PATHEXT: ".EXE", HOME: "/h" };
    expect(withPath(env, "C:\\Tools;C:\\Windows", "win32")).toEqual({
      PATHEXT: ".EXE",
      HOME: "/h",
      PATH: "C:\\Tools;C:\\Windows",
    });
    // Elsewhere Path is a variable of its own, kept.
    expect(withPath({ Path: "mine", PATH: "/bin" }, "/usr/bin:/bin", "darwin")).toEqual({
      Path: "mine",
      PATH: "/usr/bin:/bin",
    });
  });
});

describe("developmentQuadit", () => {
  it("takes only an absolute path, never a bare name the PATH would resolve", () => {
    expect(developmentQuadit("/Users/ann/quadit/bin/quadit")).toBe("/Users/ann/quadit/bin/quadit");
    expect(developmentQuadit("quadit")).toBeNull();
    expect(developmentQuadit("./bin/quadit")).toBeNull();
    expect(developmentQuadit("")).toBeNull();
    expect(developmentQuadit(undefined)).toBeNull();
  });
});
