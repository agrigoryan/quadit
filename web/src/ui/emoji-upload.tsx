// Adding one of the workspace's own emoji: an image picked from the
// computer, named (the file's name is offered), uploaded and saved. The
// emoji picker and Settings → Emoji both show it.

import { type FormEvent, useEffect, useRef, useState } from "react";
import { ImagePlus } from "lucide-react";
import { errorMessage } from "@/data/api";
import { fileSize, uploadFile } from "@/data/files";
import { mutate } from "@/data/mutate";
import { getState } from "@/data/store";
import { t } from "@/lib/i18n";
import { newId } from "@/lib/ids";
import type { CustomEmoji } from "@/types/core";
import { Button } from "@/ui/button";

/** What the server takes as an emoji's image (internal/engine/ch_emoji.go). */
const TYPES = ["image/png", "image/jpeg", "image/gif", "image/webp"];
const MAX_BYTES = 512 * 1024;
const NAME = /^[a-z0-9_-]{1,40}$/;

/** A name made from a file's: "Party Parrot.gif" is party-parrot. */
export function nameFromFile(fileName: string): string {
  const base = fileName.replace(/\.[^.]*$/, "").toLowerCase();
  return (
    base
      .replace(/[^a-z0-9_-]+/g, "-")
      .replace(/^-+|-+$/g, "")
      .slice(0, 40) || "emoji"
  );
}

/** Why an image cannot be an emoji, or "" when it can. */
function refusalOf(file: File): string {
  if (!TYPES.includes(file.type)) return t("emoji.notImage", { name: file.name });
  if (file.size > MAX_BYTES)
    return t("emoji.tooBig", { name: file.name, size: fileSize(file.size), max: fileSize(MAX_BYTES) });
  return "";
}

/** The Upload button, then the form that names the image and saves it. `onAdded` is given the emoji once it is saved. */
export function EmojiUpload({ onAdded }: { onAdded: (emoji: CustomEmoji) => void }) {
  const input = useRef<HTMLInputElement>(null);
  // The image picked, with the address it is shown at before it is sent.
  const [chosen, setChosen] = useState<{ file: File; preview: string } | null>(null);
  const [name, setName] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  // The picked image once it is on the server: a name tried again after a refusal does not send it again.
  const sent = useRef<{ file: File; id: string } | null>(null);
  // The browser keeps a picked image's address until it is let go.
  useEffect(() => {
    if (!chosen) return;
    return () => URL.revokeObjectURL(chosen.preview);
  }, [chosen]);

  function pick(picked: File | undefined) {
    if (!picked) return;
    const refusal = refusalOf(picked);
    setError(refusal);
    setChosen(refusal ? null : { file: picked, preview: URL.createObjectURL(picked) });
    setName(nameFromFile(picked.name));
  }

  function cancel() {
    setChosen(null);
    setError("");
  }

  async function save(e: FormEvent) {
    e.preventDefault();
    e.stopPropagation(); // a form around the picker (a project's settings) is not sent with it
    const clean = name.trim().toLowerCase().replace(/^:|:$/g, "");
    if (!chosen) return;
    if (!NAME.test(clean)) return setError(t("emoji.badName"));
    setBusy(true);
    setError("");
    try {
      if (sent.current?.file !== chosen.file)
        sent.current = { file: chosen.file, id: (await uploadFile(chosen.file)).id };
      const fileId = sent.current.id;
      const emoji: CustomEmoji = {
        id: newId(),
        name: clean,
        file_id: fileId,
        created_by: getState().me?.user_id ?? "",
        created_at: Date.now(),
        updated_seq: 0,
      };
      await mutate(
        { type: "emoji.create", args: { id: emoji.id, name: emoji.name, file: emoji.file_id } },
        (tx) => tx.insert("emoji", emoji),
        { quiet: true },
      );
      setChosen(null);
      onAdded(emoji);
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="flex flex-col gap-1.5">
      <input
        ref={input}
        type="file"
        accept={TYPES.join(",")}
        hidden
        onChange={(e) => {
          pick(e.target.files?.[0]);
          e.target.value = "";
        }}
      />
      {chosen ? (
        <form onSubmit={(e) => void save(e)} className="flex items-center gap-1.5">
          <img src={chosen.preview} alt="" className="size-7 shrink-0 rounded-sm object-cover" />
          <label className="flex h-7 min-w-0 flex-1 items-center rounded-md border border-line-strong bg-surface px-1.5 text-sm focus-within:border-accent">
            <span className="text-ink-3">:</span>
            <input
              autoFocus
              aria-label={t("emoji.name")}
              value={name}
              maxLength={40}
              onChange={(e) => setName(e.target.value)}
              className="min-w-0 flex-1 bg-transparent outline-none"
            />
            <span className="text-ink-3">:</span>
          </label>
          <Button type="submit" size="sm" variant="primary" disabled={busy}>
            {t("emoji.save")}
          </Button>
          <Button size="sm" variant="ghost" onClick={cancel} disabled={busy}>
            {t("common.cancel")}
          </Button>
        </form>
      ) : (
        <Button size="sm" variant="ghost" className="self-start" onClick={() => input.current?.click()}>
          <ImagePlus className="size-3.5" aria-hidden />
          {t("emoji.upload")}
        </Button>
      )}
      {error && (
        <p role="alert" className="text-xs text-danger">
          {error}
        </p>
      )}
    </div>
  );
}
