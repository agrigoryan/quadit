// Files as a grid of thumbnails: pictures, videos and text open over the
// whole screen, with the others of the grid a step away; anything else
// downloads. Used for the files of a task, of a comment and of a page's
// comment.

import { useState } from "react";
import { X } from "lucide-react";
import { cx } from "@/lib/cx";
import { shownAs } from "@/data/files";
import { t } from "@/lib/i18n";
import type { Attached, FileRow } from "@/types/core";
import { FileTile, tile } from "@/ui/file-tile";
import { Lightbox } from "@/ui/media";
import { Spinner } from "@/ui/spinner";
import { Tooltip } from "@/ui/tooltip";

/** A file on its way to the server, drawn as a waiting tile. */
export interface PendingUpload {
  id: string;
  name: string;
  /** How much of the file the server has, 0 to 100. */
  percent?: number;
  /** The connection is away; the upload carries on by itself when it is back. */
  waiting?: boolean;
}

interface Props {
  files: Attached[];
  /** Files still uploading: drawn as waiting tiles after the others. */
  pending?: PendingUpload[];
  canRemove?: (attachment: Attached) => boolean;
  onRemove?: (attachment: Attached) => void;
  /** Smaller tiles, for the files of a comment: more of them in a row where it is wide. */
  small?: boolean;
  className?: string;
}

export function FileGrid({ files, pending = [], canRemove, onRemove, small, className }: Props) {
  const [shown, setShown] = useState<FileRow | null>(null);
  if (files.length === 0 && pending.length === 0) return null;

  return (
    <>
      {/* As many tiles in a row as the grid's own width takes: it is drawn in columns of every width. */}
      <div className={cx("@container", className)}>
        <ul className={cx("grid grid-cols-3 gap-2", small ? "@md:grid-cols-5" : "@md:grid-cols-4")}>
          {files.map((a) => (
            <li key={a.id} className={cx("group", tile)}>
              <FileTile file={a.file} onOpen={setShown} />
              {onRemove && canRemove?.(a) && (
                <Tooltip label={t("detail.files.remove", { name: a.file.name })}>
                  <button
                    type="button"
                    aria-label={t("detail.files.remove", { name: a.file.name })}
                    onClick={() => onRemove(a)}
                    className="absolute top-1 right-1 flex size-6 items-center justify-center rounded-sm bg-surface text-ink-2 opacity-0 shadow-pop group-hover:opacity-100 hover:text-ink focus-visible:opacity-100 max-md:opacity-100 [@media(hover:none)]:opacity-100"
                  >
                    <X className="size-3.5" />
                  </button>
                </Tooltip>
              )}
            </li>
          ))}
          {pending.map((p) => (
            <li key={p.id} className={cx("flex flex-col items-center justify-center gap-1.5 p-2 text-center", tile)}>
              <Spinner label={t("detail.files.uploading", { name: p.name })} />
              {/* How far along it is, or why it has stopped. */}
              <span className="text-2xs font-medium text-ink-2 tnum" aria-live="polite">
                {p.waiting ? t("upload.waitingOne") : t("detail.files.percent", { n: p.percent ?? 0 })}
              </span>
              <span className="line-clamp-1 text-2xs break-all text-ink-3">{p.name}</span>
            </li>
          ))}
        </ul>
      </div>
      <Lightbox
        file={shown}
        files={files.filter((a) => shownAs(a.file)).map((a) => a.file)}
        onShow={setShown}
        onClose={() => setShown(null)}
      />
    </>
  );
}
