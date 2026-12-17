// A project's, an epic's or a milestone's description: Markdown, edited
// in place, with the @ menu and [[ page links a task's description has. The
// one who shows it decides when editing starts (the pencil here, or a
// control of its own) and gets told when it ends.

import { useState } from "react";
import { Pencil } from "lucide-react";
import { MOD } from "@/hooks/hotkeys";
import { cx } from "@/lib/cx";
import { t } from "@/lib/i18n";
import { Button, IconButton } from "@/ui/button";
import { Markdown } from "@/ui/markdown";
import { MentionTextarea } from "@/ui/mention-textarea";

interface Props {
  text: string;
  /** The project it is in: its tasks and pages come first in the @ menu. */
  projectId: string;
  /** Called with the new text, only when it changed. */
  onSave: (text: string) => void;
  /** Shown, not edited: the member may not change this project. */
  readOnly: boolean;
  editing: boolean;
  onEditingChange: (editing: boolean) => void;
  words: {
    /** The text box's name. */
    label: string;
    placeholder: string;
    /** The pencil's name. */
    edit: string;
    /** The button shown in place of an empty description; leave out to show nothing. */
    add?: string;
  };
  /** Smaller type, for a milestone under its heading. */
  small?: boolean;
  className?: string;
}

export function Description({
  text,
  projectId,
  onSave,
  readOnly,
  editing,
  onEditingChange,
  words,
  small,
  className,
}: Props) {
  // What is typed; null until the first key, so a change made elsewhere meanwhile shows.
  const [draft, setDraft] = useState<string | null>(null);

  function close() {
    setDraft(null);
    onEditingChange(false);
  }

  function save() {
    if (draft !== null && draft !== text) onSave(draft);
    close();
  }

  if (editing && !readOnly) {
    return (
      <div className={cx("max-w-3xl", className)}>
        <MentionTextarea
          autoFocus
          aria-label={words.label}
          value={draft ?? text}
          projectId={projectId}
          onChange={setDraft}
          onSubmit={save}
          placeholder={words.placeholder}
          className={small ? "min-h-16 text-sm leading-5" : "min-h-24 leading-6"}
          onKeyDown={(e) => {
            if (e.key === "Escape") {
              e.stopPropagation();
              close();
            }
          }}
        />
        <div className="mt-2 flex items-center gap-2">
          <span className="min-w-0 flex-1 truncate text-xs text-ink-3 max-sm:invisible">
            {t("detail.saveHint", { mod: MOD })}
          </span>
          <Button variant="ghost" onClick={close}>
            {t("common.cancel")}
          </Button>
          <Button variant="primary" onClick={save}>
            {t("common.save")}
          </Button>
        </div>
      </div>
    );
  }

  if (!text) {
    if (readOnly || !words.add) return null;
    return (
      <button
        type="button"
        onClick={() => onEditingChange(true)}
        className={cx(
          "-mx-1.5 flex h-8 w-full max-w-3xl items-center rounded-md px-1.5 text-left text-sm text-ink-3 hover:bg-hover hover:text-ink-2",
          className,
        )}
      >
        {words.add}
      </button>
    );
  }

  return (
    <div className={cx("group relative max-w-3xl pr-8", small && "text-sm text-ink-2", className)}>
      {/* A description is everyone's who may edit it, not one writer's: drawn as a person's. */}
      <Markdown text={text} tight={small} by="person" />
      {!readOnly && (
        <IconButton
          label={words.edit}
          size="sm"
          variant="secondary"
          onClick={() => onEditingChange(true)}
          className="absolute top-0 right-0 opacity-0 group-hover:opacity-100 focus-visible:opacity-100 [@media(hover:none)]:opacity-100"
        >
          <Pencil className="size-3" />
        </IconButton>
      )}
    </div>
  );
}
