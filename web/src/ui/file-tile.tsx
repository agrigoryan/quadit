import { cx } from "@/lib/cx";
import { isPdf, shownAs } from "@/data/files";
import { t } from "@/lib/i18n";
import type { FileRow } from "@/types/core";
import { MediaThumb } from "@/ui/media-thumb";

/** The frame a file's tile fills. */
export const tile = "relative aspect-[4/3] overflow-hidden rounded-md border border-line bg-sunken";

/** A file as a thumbnail that fills its frame: one the viewer can show opens there, a PDF in a tab of its own, any other downloads. */
export function FileTile({
  file,
  onOpen,
  className,
}: {
  file: FileRow;
  onOpen: (f: FileRow) => void;
  className?: string;
}) {
  if (shownAs(file))
    return (
      <button
        type="button"
        aria-label={t("detail.files.open", { name: file.name })}
        onClick={() => onOpen(file)}
        className={cx("block size-full", className)}
      >
        <MediaThumb file={file} className="size-full" />
      </button>
    );
  return (
    <a
      href={file.url}
      {...(isPdf(file) ? { target: "_blank", rel: "noreferrer" } : { download: file.name })}
      aria-label={t(isPdf(file) ? "detail.files.open" : "detail.files.download", { name: file.name })}
      className={cx("block size-full hover:bg-hover", className)}
    >
      <MediaThumb file={file} className="size-full bg-transparent" />
    </a>
  );
}
