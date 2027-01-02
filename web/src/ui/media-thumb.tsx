import { FileText, Music, Play } from "lucide-react";
import { cx } from "@/lib/cx";
import { fileSize, isAudio, isImage, shownAs } from "@/data/files";
import type { FileRow } from "@/types/core";

interface ThumbProps {
  file: FileRow;
  className?: string;
  /** Fit the whole picture inside the box instead of filling and cropping. */
  contain?: boolean;
}

/**
 * A still preview of a file: the picture, a video's first frame with a play
 * mark, or an icon and name for anything else. It reserves its space from
 * the file's width and height, so nothing jumps when it loads.
 */
export function MediaThumb({ file, className, contain }: ThumbProps) {
  const fit = contain ? "object-contain" : "object-cover";
  if (isImage(file)) {
    return (
      <img
        src={file.preview_url || file.url}
        alt={file.name}
        width={file.width}
        height={file.height}
        loading="lazy"
        decoding="async"
        className={cx("bg-sunken", fit, className)}
      />
    );
  }
  if (shownAs(file) === "video") {
    return (
      <span className={cx("relative block overflow-hidden bg-sunken", className)}>
        {file.preview_url ? (
          <img src={file.preview_url} alt={file.name} className={cx("size-full", fit)} loading="lazy" />
        ) : (
          <video src={file.url} preload="metadata" muted playsInline className={cx("size-full", fit)} />
        )}
        <span className="absolute inset-0 m-auto flex size-8 items-center justify-center rounded-full bg-black/55 text-white">
          <Play className="size-4 translate-x-px fill-current" aria-hidden />
        </span>
      </span>
    );
  }
  const Icon = isAudio(file) ? Music : FileText;
  return (
    <span
      className={cx("flex flex-col items-center justify-center gap-1 bg-sunken p-2 text-center text-ink-2", className)}
    >
      <Icon className="size-5" aria-hidden />
      <span className="line-clamp-2 text-2xs break-all">{file.name}</span>
      <span className="text-2xs text-ink-3">{fileSize(file.size)}</span>
    </span>
  );
}
