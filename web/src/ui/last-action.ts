// What a member last did, in words. The server records it as the last
// change the member sent and the key of what it touched ("comment.create
// SVA-63"); a person reads "commented on SVA-63", never the change's name.

import { type Key, t, isKey } from "@/lib/i18n";
import type { Changes } from "@/types/changes.gen";

/** A task's key, as the server writes one ("SVA-12"); the key of a project, a view or a claim's state is not said. */
const taskKey = /^[A-Z][A-Z0-9]{1,9}-\d+$/;

/**
 * The words for a recorded last action, naming the task when the change was
 * on one; "" when there is none, or for a change this app has no words for
 * (a newer server's).
 */
export function lastActionWords(action: string | undefined): string {
  const [type = "", key = ""] = (action ?? "").split(" ");
  const on = `didOn.${type}`;
  if (taskKey.test(key) && isKey(on)) return t(on, { key });
  const did = `did.${type}`;
  return isKey(did) ? t(did) : "";
}

type After<K, Prefix extends string> = K extends `${Prefix}${infer Rest}` ? Rest : never;
type Check<Missing extends never> = Missing;

/** Every change the server takes has words: the type check fails here, naming the change, when one has none. */
export type EveryChangeWorded = Check<Exclude<keyof Changes, After<Key, "did.">>>;
