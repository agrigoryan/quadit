// @vitest-environment jsdom
// Following the bottom of a conversation: it opens at its end, keeps there as
// activity comes while the reader is at the bottom, stops once they scroll
// up (the news then said, the way back offered), comes back with the way
// back, and follows the scroll itself growing shorter when asked to.

import { act, render } from "@testing-library/react";
import { useLayoutEffect } from "react";
import { afterEach, beforeAll, describe, expect, it, vi } from "vitest";
import { useFollowBottom } from "@/detail/transcript/follow";

/** The scroll's measures, which jsdom does not lay out: set by hand. */
const box = { height: 1000, client: 400, top: 0 };
let observers: (() => void)[] = [];
/** What the hook gave on its last render. */
const held: { current: ReturnType<typeof useFollowBottom> | null } = { current: null };
const follow = () => held.current as ReturnType<typeof useFollowBottom>;

beforeAll(() => {
  window.matchMedia ??= ((query: string) => ({ matches: false, media: query })) as unknown as typeof window.matchMedia;
  globalThis.ResizeObserver = class {
    constructor(private readonly call: () => void) {}
    observe() {
      observers.push(() => this.call());
    }
    unobserve() {}
    disconnect() {}
  } as unknown as typeof ResizeObserver;
  globalThis.requestAnimationFrame ??= (fn: FrameRequestCallback) => setTimeout(() => fn(0), 0) as unknown as number;
});

afterEach(() => {
  observers = [];
  Object.assign(box, { height: 1000, client: 400, top: 0 });
});

/** A scroll with jsdom's missing measures, the way back scrolling at once. */
function measured(el: HTMLDivElement | null) {
  if (!el || "measured" in el.dataset) return;
  el.dataset.measured = "";
  Object.defineProperties(el, {
    scrollHeight: { get: () => box.height },
    clientHeight: { get: () => box.client },
    scrollTop: {
      get: () => box.top,
      set: (v: number) => {
        box.top = Math.min(v, box.height - box.client);
      },
    },
  });
  el.scrollTo = ((opts: ScrollToOptions) => void (box.top = Math.min(opts.top ?? 0, box.height - box.client))) as never;
}

function Harness({ ready, news, resizes }: { ready: boolean; news: number; resizes?: boolean }) {
  const { attach, ...rest } = useFollowBottom(ready, news, [], "all", true, { scrollerResizes: resizes });
  useLayoutEffect(() => {
    held.current = { attach, ...rest };
  });
  return (
    <div data-task-page>
      <div data-task-scroll ref={measured}>
        <div ref={attach}>
          <button type="button" aria-expanded="false">
            A step
          </button>
        </div>
      </div>
    </div>
  );
}

const scroller = () => document.querySelector<HTMLDivElement>("[data-task-scroll]") as HTMLDivElement;
const bottom = () => box.height - box.client;

/** The reader scrolls to `top`. */
function scrollTo(top: number) {
  box.top = top;
  act(() => void scroller().dispatchEvent(new Event("scroll")));
}

describe("following the bottom", () => {
  it("opens at the end once what it opened on has arrived", () => {
    const { rerender } = render(<Harness ready={false} news={0} />);
    expect(box.top).toBe(0);
    rerender(<Harness ready news={0} />);
    expect(box.top).toBe(bottom());
    expect(follow().away).toBe(false);
  });

  it("holds still after a row is opened, and offers the way to what came", () => {
    const { rerender } = render(<Harness ready news={0} />);
    scrollTo(bottom());
    const at = box.top;
    act(
      () => void document.querySelector("[aria-expanded]")?.dispatchEvent(new MouseEvent("click", { bubbles: true })),
    );
    box.height = 1600;
    rerender(<Harness ready news={1} />);
    expect(box.top).toBe(at);
    expect(follow()).toMatchObject({ away: true, behind: true });
  });

  it("keeps at the bottom as activity comes while the reader is there", () => {
    const { rerender } = render(<Harness ready news={0} />);
    scrollTo(bottom());
    box.height = 1600;
    rerender(<Harness ready news={1} />);
    expect(box.top).toBe(bottom());
    expect(follow().behind).toBe(false);
  });

  it("stops once the reader scrolls up, says there is news, and comes back with the way back", () => {
    const { rerender } = render(<Harness ready news={0} />);
    scrollTo(100);
    expect(follow().away).toBe(true);
    box.height = 1600;
    rerender(<Harness ready news={1} />);
    // Not moved under the reader.
    expect(box.top).toBe(100);
    expect(follow().behind).toBe(true);

    act(() => follow().toBottom());
    expect(box.top).toBe(bottom());
    expect(follow().behind).toBe(false);
    expect(follow().away).toBe(false);
    // Following again.
    box.height = 2000;
    rerender(<Harness ready news={2} />);
    expect(box.top).toBe(bottom());
  });

  it("lets go as soon as the reader scrolls up, a few pixels too, and takes them along again from the end", () => {
    const { rerender } = render(<Harness ready news={0} />);
    scrollTo(bottom());
    scrollTo(bottom() - 20);
    const left = box.top;
    box.height = 1600;
    rerender(<Harness ready news={1} />);
    expect(box.top).toBe(left);
    // The way back is offered with no scroll of theirs since.
    expect(follow().away).toBe(true);

    // Nor does a little way down, short of the end, take them along.
    scrollTo(bottom() - 20);
    scrollTo(bottom() - 40);
    scrollTo(bottom() - 38);
    const short = box.top;
    box.height = 1700;
    rerender(<Harness ready news={2} />);
    expect(box.top).toBe(short);

    scrollTo(bottom());
    box.height = 1800;
    rerender(<Harness ready news={3} />);
    expect(box.top).toBe(bottom());
  });

  it("follows the scroll growing shorter (the box under it growing) when asked, at the bottom only", () => {
    render(<Harness ready news={0} resizes />);
    scrollTo(bottom());
    box.client = 300;
    act(() => observers.forEach((call) => call()));
    expect(box.top).toBe(bottom());

    scrollTo(100);
    box.client = 250;
    act(() => observers.forEach((call) => call()));
    expect(box.top).toBe(100);
  });

  it("holds still while the pointer is down in it", () => {
    const { rerender } = render(<Harness ready news={0} />);
    scrollTo(bottom());
    const list = scroller().firstElementChild as HTMLElement;
    act(() => void list.dispatchEvent(new Event("pointerdown")));
    box.height = 1600;
    rerender(<Harness ready news={1} />);
    expect(box.top).toBe(1000 - 400);
    act(() => void window.dispatchEvent(new Event("pointerup")));
    box.height = 1800;
    rerender(<Harness ready news={2} />);
    expect(box.top).toBe(bottom());
  });
});

vi.mock("@/data/run-items", () => ({ onTranscriptGrew: () => () => {} }));
