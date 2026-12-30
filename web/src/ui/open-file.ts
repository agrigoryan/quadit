// Opens a file over the whole screen from wherever text names it
// (ui/file-in-text.tsx). The viewer draws Markdown files itself, so text
// drawn from Markdown cannot hold one: the shell does (ui/file-viewer.tsx).

import { createContext } from "react";
import type { FileRow } from "@/types/core";

export const OpenFile = createContext<(file: FileRow) => void>((file) => {
  window.open(file.url, "_blank", "noopener");
});
