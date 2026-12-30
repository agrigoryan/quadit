import { type ReactNode, useState } from "react";
import type { FileRow } from "@/types/core";
import { Lightbox } from "@/ui/media";
import { OpenFile } from "@/ui/open-file";

/** The one viewer of the files named in text, for everything under it (see ui/open-file.ts). */
export function FileViewer({ children }: { children: ReactNode }) {
  const [file, setFile] = useState<FileRow | null>(null);
  return (
    <OpenFile value={setFile}>
      {children}
      <Lightbox file={file} files={file ? [file] : []} onShow={setFile} onClose={() => setFile(null)} />
    </OpenFile>
  );
}
