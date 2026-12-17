// An edit's unified diff as a person reads it: lines added and removed
// marked with the app's own tones, the file and hunk headers faint. No
// highlighting: code is monospace, as the rest of the app shows it.

import { cx } from "@/lib/cx";
import { scrollBox } from "@/detail/transcript/scroll-box";

/** What a diff line is, by its first character. */
function lineTone(line: string): string {
  if (line.startsWith("+++") || line.startsWith("---") || line.startsWith("diff ") || line.startsWith("index "))
    return "text-ink-2";
  if (line.startsWith("@@")) return "text-ink-2 bg-sunken";
  if (line.startsWith("+")) return "bg-ok-soft text-ink";
  if (line.startsWith("-")) return "bg-danger-soft text-ink";
  return "text-ink-2";
}

export function Diff({ text, label }: { text: string; label: string }) {
  const lines = text.replace(/\n$/, "").split("\n");
  return (
    <pre
      {...scrollBox(label)}
      className="max-h-96 overflow-auto rounded-md border border-line bg-surface py-1 font-mono text-xs leading-5 focus-visible:outline-2 focus-visible:outline-accent"
    >
      <code className="block min-w-fit">
        {lines.map((line, i) => (
          // A diff's lines have no identity but their place.
          <span key={i} className={cx("block px-2 whitespace-pre", lineTone(line))}>
            {line || " "}
          </span>
        ))}
      </code>
    </pre>
  );
}
