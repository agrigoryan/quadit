// The agent's words while it is still saying them: a `text` item that is
// `running` is rewritten with the text so far, a few times a second. Drawn
// as Markdown as far as it goes, cut in two: the blocks it has finished
// (each drawn once and kept, so a long text is not read again with every
// rewrite) and the block it is in, the only one read again. That last block
// is tidied so that it does not change its look once the next letters come:
//
// - a last line that is still only marks (`-`, `1.`, `#`, `>`, a fence's
//   first backticks, `---` under a paragraph) waits for its first word: a
//   lone `-` would make the paragraph above it a heading for a moment, a
//   lone `` ` `` a stray character;
// - emphasis, strikethrough and inline code opened and not yet closed are
//   closed for the drawing, so that `**bold` is bold at once instead of
//   showing its asterisks until the closing ones come;
// - a link whose address is still coming shows its words;
// - a code fence still open runs to the end, as Markdown has it, and closes
//   in place.
//
// A block ends at a blank line followed by a line that starts a new one at
// the left margin; a list's next item and a line indented under an item
// are the same block, so a list, and a code fence, grow as one.

/** A text so far, cut where it is safe: `done` blocks will not change; `tail` is the one being written. */
export interface Grown {
  done: string[];
  tail: string;
}

const FENCE = /^ {0,3}(`{3,}|~{3,})/;
const LIST_ITEM = /^([-*+]|\d{1,9}[.)])(\s|$)/;

/** The text's finished blocks and the block being written. */
export function splitGrowing(text: string): Grown {
  const lines = text.split("\n");
  const done: string[] = [];
  let start = 0;
  let fence = "";
  let blank = false;
  for (let i = 0; i < lines.length; i++) {
    const line = lines[i] ?? "";
    // The last line may still be coming: it starts nothing yet.
    const whole = i < lines.length - 1;
    const opens = FENCE.exec(line);
    if (fence) {
      if (opens && opens[1]?.[0] === fence[0] && (opens[1]?.length ?? 0) >= fence.length && line.trim() === opens[1])
        fence = "";
      blank = false;
      continue;
    }
    if (line.trim() === "") {
      blank = true;
      continue;
    }
    if (blank && whole && i > start && !/^\s/.test(line) && !LIST_ITEM.test(line)) {
      done.push(lines.slice(start, i).join("\n").trimEnd());
      start = i;
    }
    blank = false;
    if (opens && whole) fence = opens[1] ?? "";
  }
  return { done, tail: lines.slice(start).join("\n") };
}

/** A partial last line made only of marks, with no word yet. */
const ONLY_MARKS = /^[\s\-*+=_#>|~`.)[\]\d]*$/;

/** The block being written, as it is drawn: see the file's comment. */
export function settleTail(tail: string): string {
  let text = tail;
  const cut = text.lastIndexOf("\n");
  const last = text.slice(cut + 1);
  if (last.trim() !== "" && ONLY_MARKS.test(last)) text = text.slice(0, cut + 1);
  // Inside a fence still open, everything is code as it is.
  if (openFence(text)) return text;
  const para = text.slice(text.lastIndexOf("\n\n") + 1);
  const closers = openInline(para);
  if (!closers && !/\[[^\]\n]*\]\([^)\s]*$/.test(para)) return text;
  // A link whose address is coming: its words only, for now.
  text = text.replace(/\[([^\]\n]*)\]\([^)\s]*$/, "$1");
  return closers ? text.trimEnd() + closers : text;
}

function openFence(text: string): boolean {
  let fence = "";
  for (const line of text.split("\n")) {
    const opens = FENCE.exec(line);
    if (!opens) continue;
    const run = opens[1] ?? "";
    if (!fence) fence = run;
    else if (run[0] === fence[0] && run.length >= fence.length && line.trim() === run) fence = "";
  }
  return fence !== "";
}

/**
 * The closers of what a paragraph opened and did not close: inline code,
 * `**`, `~~`, then `*` and `_`, innermost last opened first. A mark opens
 * where a word follows it and closes where one comes before it; `_` inside
 * a word (snake_case) is no mark; a list's `*` at a line's start is none.
 */
function openInline(para: string): string {
  const ticks = para.match(/`+/g) ?? [];
  // Code spans hold no emphasis: taken out before the marks are counted.
  let rest = para.replace(/`[^`\n]*`/g, "");
  if (ticks.length % 2 === 1) {
    const at = rest.lastIndexOf("`");
    return "`" + closersOf(rest.slice(0, at));
  }
  rest = rest.replace(/^\s*[*+-]\s/gm, "");
  return closersOf(rest);
}

function closersOf(text: string): string {
  const open: string[] = [];
  const re = /\*\*|~~|\*|_/g;
  for (let m = re.exec(text); m; m = re.exec(text)) {
    const mark = m[0];
    const before = text[m.index - 1] ?? " ";
    const after = text[m.index + mark.length] ?? " ";
    const wordBefore = /\S/.test(before);
    const wordAfter = /\S/.test(after);
    if (mark === "_" && /\w/.test(before) && /\w/.test(after)) continue;
    const top = open.lastIndexOf(mark);
    if (top >= 0 && wordBefore) open.splice(top);
    else if (wordAfter) open.push(mark);
  }
  return open.reverse().join("");
}
