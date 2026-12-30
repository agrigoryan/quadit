import { useContext } from "react";
import { cx } from "@/lib/cx";
import { isImage } from "@/data/files";
import { t } from "@/lib/i18n";
import type { FileRow } from "@/types/core";
import { FileTile, tile } from "@/ui/file-tile";
import { OpenFile } from "@/ui/open-file";

/** How tall a picture stands in a text at most; all of it shows in the viewer. */
const MOST_REM = 26;

/**
 * A file a text shows in its place (Markdown's `![words](address)`): a
 * picture whole, at its own size as far as the text's width and MOST_REM
 * allow, its room kept while it loads; anything else as its tile. A click
 * opens it in the viewer, or downloads what the viewer cannot show.
 */
export function FileInText({ file, alt }: { file: FileRow; alt?: string }) {
  const open = useContext(OpenFile);
  if (!isImage(file))
    return (
      <span className={cx("inline-block w-40 max-w-full align-top", tile)}>
        <FileTile file={file} onOpen={open} />
      </span>
    );
  const { width, height } = file;
  const room =
    width && height
      ? { width: `min(${width}px, ${(MOST_REM * width) / height}rem)`, aspectRatio: `${width} / ${height}` }
      : { maxHeight: `${MOST_REM}rem` };
  return (
    <button
      type="button"
      aria-label={t("detail.files.open", { name: alt || file.name })}
      onClick={(e) => {
        // A picture inside a link opens the picture, not the link too.
        e.preventDefault();
        open(file);
      }}
      className="inline-block max-w-full cursor-zoom-in align-top"
    >
      <img src={file.url} alt={alt || file.name} loading="lazy" decoding="async" style={room} />
    </button>
  );
}
