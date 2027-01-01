// The page over a server's window whose page could not be loaded
// (src/main/connection-error.ts). Its address carries what it says:
// connection-error.html?name=…&origin=…&reason=…, with oldData=yes when the
// server on this computer refused the data of an earlier Quadit.

import type { PagesApi } from "@/shared/pages-api";

const api = window.quaditPages as PagesApi;
const said = new URLSearchParams(location.search);
const text = (id: string, value: string) => {
  const found = document.getElementById(id);
  if (found) found.textContent = value;
};

const oldData = said.get("oldData") === "yes";
const title = oldData ? "Your data needs to be brought over" : `${said.get("name") ?? "The server"} cannot be reached`;
text("title", title);
text("origin", oldData ? "" : (said.get("origin") ?? ""));
text("reason", said.get("reason") ?? "");
document.title = title;
if (oldData) {
  text("hint", "");
  const guide = document.getElementById("guide");
  if (guide) guide.hidden = false;
  guide?.addEventListener("click", () => api.openOldDataGuide());
  document.getElementById("retry")?.classList.remove("primary");
}
document.getElementById("retry")?.addEventListener("click", () => api.retryServer());
// The network is back: no need to wait for the next try.
addEventListener("online", () => api.retryServer());
