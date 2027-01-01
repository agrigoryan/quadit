// What a reviewer noted beside its verdict: it held nothing up and nobody
// works on it, so it is one line until somebody opens it.

import { useState } from "react";
import { ChevronRight } from "lucide-react";
import { t } from "@/lib/i18n";
import { cx } from "@/lib/cx";

export function ReviewNotes({ notes }: { notes: readonly string[] | undefined }) {
  const [opened, setOpened] = useState(false);
  if (!notes?.length) return null;
  return (
    <div className="flex flex-col gap-1 border-t border-line py-2 pr-3 pl-10">
      <button
        type="button"
        aria-expanded={opened}
        onClick={() => setOpened(!opened)}
        className="-ml-1 flex w-fit items-center gap-1 rounded-sm px-1 text-left text-xs text-ink-2 hover:bg-hover hover:text-ink max-md:min-h-9"
      >
        <ChevronRight className={cx("size-3 shrink-0 transition-transform", opened && "rotate-90")} aria-hidden />
        {t("reviews.notes", { n: notes.length })}
      </button>
      {opened && (
        <ul className="flex list-disc flex-col gap-1 pl-4 text-sm text-ink-2">
          {notes.map((note) => (
            <li key={note} className="break-words">
              {note}
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}
