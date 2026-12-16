// When the person last used each of the app's web contents: a click, a
// key or a touch, as the system handed it to the window (Electron's
// input-event, which a page's own script cannot make). The app's question
// about this computer (computer.ts) is not asked again after a refusal
// until the person has used the asking page's window since.

/** What a page receives input as: enough of Electron's WebContents. */
export interface Watched {
  id: number;
  on(event: "input-event", listener: (event: unknown, input: { type: string }) => void): unknown;
  once(event: "destroyed", listener: () => void): unknown;
}

/** The kinds of input that are the person's: not a mouse merely moving over the window. */
const PERSON = new Set(["mouseDown", "rawKeyDown", "keyDown", "char", "gestureTap", "touchStart"]);

export class WindowUse {
  private last = new Map<number, number>();

  constructor(private now: () => number = Date.now) {}

  /** Notes each use of `contents`, until it is gone. */
  watch(contents: Watched) {
    const { id } = contents;
    contents.on("input-event", (_event, input) => {
      if (PERSON.has(input.type)) this.last.set(id, this.now());
    });
    contents.once("destroyed", () => this.last.delete(id));
  }

  /** Whether `contents` was used after `since`. */
  since(contents: { id: number }, since: number): boolean {
    return (this.last.get(contents.id) ?? -Infinity) > since;
  }
}
