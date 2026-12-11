// The find bar's count (find-bar.ts), apart from the page for its tests.

/** What the count says of a search for `text`: "3 of 12", "No results", or nothing while there is no text. */
export function countWords(text: string, active: number, matches: number): string {
  if (!text) return "";
  if (matches === 0) return "No results";
  return `${active} of ${matches}`;
}
