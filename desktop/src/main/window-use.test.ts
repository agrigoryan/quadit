import { describe, expect, it } from "vitest";
import { type Watched, WindowUse } from "@/main/window-use";

/** A stand-in web contents that the system hands input to. */
function contents(id: number) {
  const listeners: Record<string, ((...args: unknown[]) => void)[]> = {};
  const watched: Watched = {
    id,
    on: (event, listener) => (listeners[event] ??= []).push(listener as (...args: unknown[]) => void),
    once: (event, listener) => (listeners[event] ??= []).push(listener),
  };
  return {
    watched,
    input: (type: string) => listeners["input-event"]?.forEach((l) => l({}, { type })),
    destroy: () => listeners.destroyed?.forEach((l) => l()),
  };
}

describe("WindowUse", () => {
  it("notes a click or a key the system gave a window, not the mouse merely passing over it", () => {
    let now = 10;
    const use = new WindowUse(() => now);
    const page = contents(1);
    use.watch(page.watched);
    expect(use.since({ id: 1 }, 5)).toBe(false);
    page.input("mouseMove");
    page.input("mouseEnter");
    expect(use.since({ id: 1 }, 5)).toBe(false);
    now = 20;
    page.input("mouseDown");
    expect(use.since({ id: 1 }, 15)).toBe(true);
    expect(use.since({ id: 1 }, 20)).toBe(false);
    now = 30;
    page.input("rawKeyDown");
    expect(use.since({ id: 1 }, 25)).toBe(true);
    // Another window's use is its own.
    expect(use.since({ id: 2 }, 0)).toBe(false);
    page.destroy();
    expect(use.since({ id: 1 }, 0)).toBe(false);
  });
});
