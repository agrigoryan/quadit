// The find bar over a server window's page (src/main/find-bar.ts): the page
// is searched as the text is typed; Enter and ↓ go to the next match,
// Shift+Enter and ↑ to the one before; Escape and ✕ take the bar away.

import { element } from "@/pages/dom";
import { countWords } from "@/pages/find-words";
import { FIND_TEXT_MAX, type PagesApi } from "@/shared/pages-api";

const api = window.quaditPages as PagesApi;
const field = element<HTMLInputElement>("text");
const count = element("count");

field.maxLength = FIND_TEXT_MAX;
field.addEventListener("input", () => void api.find(field.value, true));
field.addEventListener("keydown", (event) => {
  // An Enter or Escape that ends an input method's composing is the field's own.
  if (event.key !== "Enter" || event.isComposing) return;
  event.preventDefault();
  void api.find(field.value, !event.shiftKey);
});
// Anywhere in the bar, the field or a button.
addEventListener("keydown", (event) => {
  if (event.key !== "Escape" || event.isComposing) return;
  event.preventDefault();
  void api.closeFind();
});
element("previous").addEventListener("click", () => void api.find(field.value, false));
element("next").addEventListener("click", () => void api.find(field.value, true));
element("close").addEventListener("click", () => void api.closeFind());

api.onFind((news) => {
  if (news.kind === "focus") {
    field.focus();
    field.select();
    return;
  }
  // What was found for text the field no longer holds is old: what is found for its text is on its way.
  if (news.text === field.value) count.textContent = countWords(news.text, news.active, news.matches);
});
field.focus();
