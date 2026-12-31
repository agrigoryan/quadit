import { cx } from "@/lib/cx";

/** The logo's four squares, clockwise from the top left, in the order of the grid. */
const delays = ["", "[animation-delay:-1.2s]", "[animation-delay:-0.4s]", "[animation-delay:-0.8s]"];

/**
 * An agent is at work: the logo's four squares, lit one after another. For
 * something that loads, see Spinner. Sized by its class (size-3 unless
 * given), in the colour of the text. Where less motion is asked for it
 * stands still with its first square lit. Give a label where no words
 * beside it say the same.
 */
export function WorkingMark({ className = "size-3", label }: { className?: string; label?: string }) {
  return (
    <span
      // oxlint-disable-next-line jsx-a11y/prefer-tag-over-role -- a mark drawn with CSS, said by its label
      role={label ? "img" : undefined}
      aria-label={label}
      aria-hidden={label ? undefined : true}
      className={cx("grid shrink-0 grid-cols-2 gap-0.5", className)}
    >
      {delays.map((delay, i) => (
        <span
          key={delay}
          className={cx(
            "animate-lit rounded-[1.5px] bg-current motion-reduce:animate-none",
            i > 0 && "motion-reduce:opacity-25",
            delay,
          )}
        />
      ))}
    </span>
  );
}
