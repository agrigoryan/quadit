// The agent's words while it is still saying them: a `text` item that is
// `running` is rewritten with the text so far, a few times a second. Drawn
// as Markdown as far as it goes, cut in two: the blocks it has finished
// (each drawn once and kept, so a long text is not read again with every
// rewrite) and the block it is in, the only one read again.
//
// A block ends at a blank line followed by a line that starts a new one at
// the left margin; a list's next item and a line indented under an item
// are the same block, so a list, and a code fence at the margin, grow as
// one. Where a cut could change what Markdown makes of the text, there is
// none: a text with a reference or footnote definition (`[g]: …`, `[^1]:
// …`, which the whole text needs) is drawn whole, and from the first fence
// that is indented or inside a list or a quote, or the first line that
// starts an HTML block, the rest is one block.
//
// The block being written is tidied so that it does not change its look
// once the next letters come, where that is sure; where it is not (inside
// code, past an escape, a paragraph longer than a bound), it is left as it
// is:
//
// - a last line that is still only marks (`-`, `1.`, `#`, `>`, a fence's
//   first backticks, `---` under a paragraph) waits for its first word: a
//   lone `-` would make the paragraph above it a heading for a moment;
// - a table's first row waits until its second is whole, so that its bars
//   never show as text;
// - emphasis, strikethrough and inline code opened and not yet closed are
//   closed for the drawing, so that `**bold` is bold at once;
// - a link whose address is still coming shows its words.
//
// Everything here reads the text once, or a bounded part of it: the text is
// an agent's, and may be anything.

/** A text so far, cut where it is safe: `done` blocks will not change; `tail` is the one being written. */
export interface Grown {
  done: string[];
  tail: string;
}

/** A fence at the margin, as a block's first line. */
const FENCE = /^ {0,3}(`{3,}|~{3,})/;
/** A fence anywhere else: indented, or after a list's or a quote's marker. */
const FENCE_INSIDE = /^[ \t]*(?:(?:[-*+]|\d{1,9}[.)]|>)[ \t]*)+(?:`{3,}|~{3,})|^(?: {4}|\t)[ \t]*(?:`{3,}|~{3,})/;
const LIST_ITEM = /^([-*+]|\d{1,9}[.)])(\s|$)/;
const HTML_BLOCK = /^ {0,3}<[A-Za-z!?/]/;
const DEFINITION = /^ {0,3}\[\^?[^\]\n]{1,999}\]:/m;

/** Whether a fence line closes the one `fence` opened: the same mark, as long or longer, nothing after it. */
const closes = (line: string, fence: string) => {
  const m = FENCE.exec(line);
  const run = m?.[1] ?? "";
  return !!m && run[0] === fence[0] && run.length >= fence.length && line.trim() === run;
};

/** The text's finished blocks and the block being written. */
export function splitGrowing(text: string): Grown {
  if (DEFINITION.test(text)) return { done: [], tail: text };
  const lines = text.split("\n");
  const done: string[] = [];
  let start = 0;
  let fence = "";
  let blank = false;
  for (let i = 0; i < lines.length; i++) {
    const line = lines[i] ?? "";
    // The last line may still be coming: it starts nothing yet.
    const whole = i < lines.length - 1;
    if (fence) {
      if (closes(line, fence)) fence = "";
      blank = false;
      continue;
    }
    if (line.trim() === "") {
      blank = true;
      continue;
    }
    if (blank && whole && i > start && !/^\s/.test(line) && !LIST_ITEM.test(line)) {
      done.push(withoutBlankEnd(lines.slice(start, i).join("\n")));
      start = i;
    }
    // Past here, what Markdown makes of a blank line is not sure: no more cuts.
    if (FENCE_INSIDE.test(line) || HTML_BLOCK.test(line)) break;
    blank = false;
    const opens = FENCE.exec(line);
    if (opens && whole) fence = opens[1] ?? "";
  }
  return { done, tail: lines.slice(start).join("\n") };
}

/** A block without the blank lines after it; a code line's own spaces stay. */
function withoutBlankEnd(block: string): string {
  let end = block.length;
  for (;;) {
    const cut = block.lastIndexOf("\n", end - 1);
    if (cut < 0 || block.slice(cut + 1, end).trim() !== "") return block.slice(0, end);
    end = cut;
  }
}

/** The most of a paragraph the tidying reads; a longer one is left as it is. */
const SETTLE_MOST = 4000;
/** How far back from the end the tidying looks for a link whose address is coming. */
const LINK_MOST = 2000;
/** A partial last line made only of marks, with no word yet; or digits that may yet be a numbered item's (`12` before `12.`). */
const ONLY_MARKS = /^[\s\-*+=_#>|~`.)[\]]*$|^[\s>*+-]*\d{1,9}[.)]?\s*$/;

/** The block being written, as it is drawn: see the file's comment. */
export function settleTail(tail: string): string {
  // Inside code, everything is as it is: a fence still open, a fence or HTML not at the margin, indented code.
  if (unsure(tail)) return tail;
  let text = tail;
  const cut = text.lastIndexOf("\n");
  const last = text.slice(cut + 1);
  if (last.trim() !== "" && last.length <= SETTLE_MOST && ONLY_MARKS.test(last)) text = text.slice(0, cut + 1);
  const at = text.lastIndexOf("\n\n");
  const para = text.slice(at + 1);
  if (para.length > SETTLE_MOST) return text;
  if (tableStart(para)) return text.slice(0, at + 1);
  // An escape makes a mark a letter: what it opens is not sure.
  if (/\\[`*_~[\]()!]/.test(para)) return text;
  const code = openCode(para);
  if (code) return text + "`".repeat(code.length) + closersOf(para.slice(0, code.at));
  // A mark whose word is still to come (`1. **`) waits for it, as a line of only marks does.
  const bare = /(?:^|[\s(])(\*{1,3}|_{1,3}|~~)$/.exec(para);
  if (bare?.[1]) return settleTail(text.slice(0, text.length - bare[1].length));
  const link = openLink(para);
  const words = link ? para.slice(0, link.start) + link.words : para;
  const closers = closersOf(words);
  if (!link && !closers) return text;
  return text.slice(0, at + 1) + (closers ? words.trimEnd() + closers : words);
}

/** Whether the block is or may be code where the tidying cannot tell: then it is drawn as it is. */
function unsure(tail: string): boolean {
  let fence = "";
  let previous = "";
  for (const line of tail.split("\n")) {
    if (fence) {
      if (closes(line, fence)) fence = "";
    } else if (FENCE_INSIDE.test(line) || HTML_BLOCK.test(line)) {
      return true;
    } else {
      const opens = FENCE.exec(line);
      if (opens) fence = opens[1] ?? "";
      // An indented line after a blank one, or in a list: code, or a list's own paragraph; not sure which.
      else if (/^( {4}|\t)/.test(line) && (previous.trim() === "" || LIST_ITEM.test(previous.trimStart()))) return true;
    }
    previous = line;
  }
  return fence !== "";
}

/** A paragraph that is only a table's first row so far: its second row (the bars under the heads) is not whole. */
function tableStart(para: string): boolean {
  const first = para.trimStart();
  // Lines ended by a newline: the last piece is still coming.
  return first.startsWith("|") && first.split("\n").length - 1 < 2;
}

/**
 * The paragraph's code spans, in one pass: each run of backticks opens a
 * span that the next run of the same length closes (runs of other lengths
 * inside it are its letters). `spans` are the closed ones, `[start, end)`;
 * `open` the one still open at the end, if any.
 */
function codeSpans(para: string): { spans: [number, number][]; open: { at: number; length: number } | null } {
  const spans: [number, number][] = [];
  let open: { at: number; length: number } | null = null;
  for (let i = 0; i < para.length;) {
    if (para[i] !== "`") {
      i++;
      continue;
    }
    let j = i;
    while (para[j] === "`") j++;
    const length = j - i;
    if (!open) open = { at: i, length };
    else if (open.length === length) {
      spans.push([open.at, j]);
      open = null;
    }
    i = j;
  }
  return { spans, open };
}

/** The code span still open at the paragraph's end, if any. */
const openCode = (para: string) => codeSpans(para).open;

/**
 * A link at the paragraph's end whose address is still coming (`[words](ht`),
 * found in one scan back over its last line's last letters: where it starts
 * and the words it shows meanwhile. None where a backtick is in it.
 */
function openLink(para: string): { start: number; words: string } | null {
  const from = Math.max(para.lastIndexOf("\n") + 1, para.length - LINK_MOST);
  let address = -1;
  for (let i = para.length - 1; i >= from; i--) {
    const c = para[i];
    if (address < 0) {
      if (c === ")" || c === " " || c === "\t" || c === "`") return null;
      if (c === "(" && para[i - 1] === "]") {
        address = i - 1;
        i--;
      }
    } else if (c === "]" || c === "`") {
      return null;
    } else if (c === "[") {
      const start = para[i - 1] === "!" ? i - 1 : i;
      return { start, words: para.slice(i + 1, address) };
    }
  }
  return null;
}

/**
 * The closers of what a paragraph opened and did not close: `**`, `~~`, `*`
 * and `_`, innermost last opened first. A mark opens where a word follows it
 * and closes where one comes before it; `_` inside a word (snake_case) is no
 * mark; a list's `*` at a line's start is none; code spans hold none. One
 * pass, each mark put on the stack and taken off once.
 */
function closersOf(text: string): string {
  const stack: string[] = [];
  const where: Record<string, number[]> = { "**": [], "~~": [], "*": [], _: [] };
  const { spans } = codeSpans(text);
  let span = 0;
  let lineStart = true;
  for (let i = 0; i < text.length;) {
    const inCode = spans[span];
    if (inCode && i >= inCode[0]) {
      // A code span: skipped whole.
      i = inCode[1];
      span++;
      lineStart = false;
      continue;
    }
    const c = text[i] ?? "";
    if (c === "\n") {
      lineStart = true;
      i++;
      continue;
    }
    if (lineStart && (c === " " || c === "\t")) {
      i++;
      continue;
    }
    // A list's marker at a line's start is no emphasis.
    if (lineStart && (c === "*" || c === "+") && /\s/.test(text[i + 1] ?? " ")) {
      lineStart = false;
      i += 2;
      continue;
    }
    lineStart = false;
    const mark = text.startsWith("**", i) ? "**" : text.startsWith("~~", i) ? "~~" : c === "*" || c === "_" ? c : "";
    if (!mark) {
      i++;
      continue;
    }
    const before = text[i - 1] ?? " ";
    const after = text[i + mark.length] ?? " ";
    i += mark.length;
    if (mark === "_" && /\w/.test(before) && /\w/.test(after)) continue;
    const open = where[mark] ?? [];
    const top = open[open.length - 1];
    if (top !== undefined && /\S/.test(before)) {
      while (stack.length > top) where[stack.pop() ?? ""]?.pop();
    } else if (/\S/.test(after)) {
      open.push(stack.length);
      stack.push(mark);
    }
  }
  return stack.reverse().join("");
}
