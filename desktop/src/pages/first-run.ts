// The first run's page (src/main/first-run.ts; desktop contract §10), laid
// over the window it ends in: Welcome, the person's name and "Set up on this
// computer", which turns into its own progress and, failing, into "Try
// again" with the reason; or "Connect to a server instead", the address form
// (the only way in a copy of the app without a server to run, one run from
// source). Set up, the workspace is there under the page, which fades away
// (first-run.css); a server added there takes the window. Either way the
// first run is over.

import { element, make } from "@/pages/dom";
import type { PagesApi } from "@/shared/pages-api";

const api = window.quaditPages as PagesApi;
const stillMotion = () => matchMedia("(prefers-reduced-motion: reduce)").matches;
/** How long the page's going takes (first-run.css's --leave). */
const LEAVE_MS = 200;

const welcome = element<HTMLElement>("welcome");
const here = element<HTMLFormElement>("here");
const nameInput = here.elements.namedItem("name") as HTMLInputElement;
const go = element<HTMLButtonElement>("go");
const fine = element<HTMLParagraphElement>("fine");
const toConnect = element<HTMLButtonElement>("to-connect");
const connectForm = element<HTMLFormElement>("connect");
const address = connectForm.elements.namedItem("address") as HTMLInputElement;
const add = element<HTMLButtonElement>("add");
const connectError = element<HTMLParagraphElement>("connect-error");
const addInsecure = element<HTMLButtonElement>("add-insecure");
const toHere = element<HTMLButtonElement>("to-here");

const FINE_HERE = "Quadit runs on this computer while the app is open. Nothing else to install, no password to choose.";
const FINE_KEPT = "Quadit on this computer still has its data from before: setting it up opens it again.";
let fineAtRest = FINE_HERE;

/** Which of Welcome's forms shows. */
function showForm(which: "here" | "connect", canSetUpHere: boolean) {
  here.hidden = which !== "here";
  connectForm.hidden = which !== "connect";
  toHere.hidden = !canSetUpHere;
  (which === "here" ? nameInput : address).focus();
}

/**
 * Welcome's main button and the line under it: at rest, starting, failed
 * (the button tries again), or asking for the name.
 */
function setUpState(state: { kind: "rest" } | { kind: "starting" } | { kind: "failed" | "asking"; reason: string }) {
  const starting = state.kind === "starting";
  const said = state.kind === "failed" || state.kind === "asking";
  welcome.classList.toggle("starting", starting);
  nameInput.readOnly = starting;
  toConnect.disabled = starting;
  go.disabled = starting;
  fine.classList.toggle("error", said);
  fine.setAttribute("role", said ? "alert" : "status");
  if (starting) {
    nameInput.blur();
    go.replaceChildren(make("span", "", "spinner"), document.createTextNode("Starting Quadit…"));
    fine.textContent = "Making your workspace. This takes a few seconds the first time.";
  } else if (said) {
    go.textContent = state.kind === "failed" ? "Try again" : "Set up on this computer";
    fine.textContent = state.reason;
  } else {
    go.textContent = "Set up on this computer";
    fine.textContent = fineAtRest;
  }
}

async function setUp() {
  const name = nameInput.value.trim();
  if (!name) {
    setUpState({ kind: "asking", reason: "Type your name first." });
    nameInput.focus();
    return;
  }
  setUpState({ kind: "starting" });
  const done = await api.setUpHere(name);
  if (!done.ok) {
    setUpState({ kind: "failed", reason: done.error });
    go.focus();
    return;
  }
  // The app signed in, and the workspace is there under this page.
  await leave();
}

/** Adds the server the address form holds; `allowInsecure` is the person's yes to a plain http address. */
async function addServer(allowInsecure: boolean) {
  connectError.textContent = "";
  addInsecure.hidden = true;
  add.disabled = true;
  const done = await api.connectServer(address.value, allowInsecure);
  add.disabled = false;
  // Added: its window is this one, on its sign-in page, and the app has taken this page away.
  if (done.ok) return;
  connectError.textContent = done.error;
  addInsecure.hidden = !done.insecure;
}

/** The first run is over: this page fades, showing the window under it, and goes. */
async function leave() {
  if (!stillMotion()) {
    document.body.classList.add("leaving");
    await wait(LEAVE_MS);
  }
  await api.endFirstRun();
}

function wait(ms: number): Promise<void> {
  return new Promise((done) => setTimeout(done, ms));
}

here.addEventListener("submit", (event) => {
  event.preventDefault();
  if (!welcome.classList.contains("starting")) void setUp();
});
toConnect.addEventListener("click", () => showForm("connect", true));
toHere.addEventListener("click", () => showForm("here", true));
connectForm.addEventListener("submit", (event) => {
  event.preventDefault();
  void addServer(false);
});
addInsecure.addEventListener("click", () => void addServer(true));
// The yes was for the address shown: another address asks again.
address.addEventListener("input", () => (addInsecure.hidden = true));

async function start() {
  const [local, name] = await Promise.all([api.localServer(), api.accountName().catch(() => "")]);
  if (!local.available) {
    showForm("connect", false);
    return;
  }
  nameInput.value = name;
  fineAtRest = local.dataKept ? FINE_KEPT : FINE_HERE;
  setUpState({ kind: "rest" });
  showForm("here", true);
}

void start();
