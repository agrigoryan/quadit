import { describe, expect, it } from "vitest";
import { countWords } from "@/pages/find-words";

describe("the find bar's count", () => {
  it("says which match is shown of how many", () => {
    expect(countWords("lease", 3, 12)).toBe("3 of 12");
    expect(countWords("lease", 1, 1)).toBe("1 of 1");
  });

  it("says there are none when the text matches nothing", () => {
    expect(countWords("zzz", 0, 0)).toBe("No results");
  });

  it("says nothing while the field is empty", () => {
    expect(countWords("", 0, 0)).toBe("");
  });
});
