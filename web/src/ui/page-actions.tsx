// What a page puts in the top bar, at the right of its name: a switch of
// the page's own, which would otherwise need a bar to itself.

import { type ReactNode } from "react";
import { createPortal } from "react-dom";
import { create } from "zustand";

/** The place for it, once the top bar is drawn. */
const usePlace = create<{ place: HTMLElement | null }>(() => ({ place: null }));
const setPlace = (place: HTMLElement | null) => usePlace.setState({ place });

export const PageActionsPlace = () => <div ref={setPlace} className="flex shrink-0 items-center gap-2 empty:hidden" />;

/** Shows `children` in the top bar while the page is. */
export function PageActions({ children }: { children: ReactNode }) {
  const place = usePlace((s) => s.place);
  return place && createPortal(children, place);
}
