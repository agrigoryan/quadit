// A file of the workspace named by its address in a text (/f/ID/NAME, with
// whatever host the server had when it was written): its details, asked of
// the server, which gives them only to those who may see the file.

import { useQuery } from "@tanstack/react-query";
import { api, workspacePath } from "@/data/api";
import { inWorkspace, isNotFound } from "@/data/query";
import { useStore } from "@/data/store";
import { localPath } from "@/lib/url";
import type { FileRow } from "@/types/core";

const FILE_PATH = /^\/f\/([0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12})\//i;

/** The id of the file an address names, or null when it is no file's. */
export function fileIdOf(address: string): string | null {
  try {
    const url = new URL(address, document.baseURI);
    return /^https?:$/.test(url.protocol) ? (FILE_PATH.exec(url.pathname)?.[1]?.toLowerCase() ?? null) : null;
  } catch {
    return null;
  }
}

/** The file, null when it is not there for this person, and undefined until that is known. */
export function useFileNamed(id: string): FileRow | null | undefined {
  const slug = useStore((s) => s.slug);
  const read = useQuery({
    queryKey: [...inWorkspace(slug), "file", id],
    queryFn: async ({ signal }) => {
      try {
        const file = await api.get<FileRow>(workspacePath(slug, `/files/${id}`), signal);
        // One still going up has no address yet.
        if (file.state !== "ready") return null;
        return { ...file, url: localPath(file.url) ?? file.url, preview_url: localPath(file.preview_url) };
      } catch (err) {
        if (isNotFound(err)) return null;
        throw err;
      }
    },
  });
  // Asked again each time it is drawn, as who may see it can change; what is known stays drawn meanwhile.
  return read.data === undefined && read.isError ? null : read.data;
}
