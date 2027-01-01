// The preload of the app's own bundled pages (shared/pages-api.ts names
// them): window.quaditPages, each method one IPC call. The main
// process answers only frames loaded from the app's own files.
//
// Sandboxed: only `electron`'s renderer modules are here, no Node.

import { contextBridge, ipcRenderer } from "electron";
import { type FindNews, PAGES_CHANGED, PAGES_CHANNEL, PAGES_FIND, type PagesApi } from "@/shared/pages-api";

const call =
  <K extends keyof PagesApi>(name: K) =>
  (...args: unknown[]) =>
    ipcRenderer.invoke(PAGES_CHANNEL + name, ...args);

const api: PagesApi = {
  listServers: call("listServers"),
  checkServer: call("checkServer"),
  addServer: call("addServer"),
  removeServer: call("removeServer"),
  openServer: call("openServer"),
  signIn: call("signIn"),
  takeInvitation: call("takeInvitation"),
  localServer: call("localServer"),
  setUpHere: call("setUpHere"),
  connectServer: call("connectServer"),
  endFirstRun: call("endFirstRun"),
  controlLocalServer: call("controlLocalServer"),
  showLocalServerFiles: call("showLocalServerFiles"),
  summaries: call("summaries"),
  openPath: call("openPath"),
  act: call("act"),
  fitPanel: call("fitPanel"),
  openCapture: call("openCapture"),
  capture: call("capture"),
  lastCapture: call("lastCapture"),
  showWelcome: call("showWelcome"),
  accountName: call("accountName"),
  setupState: call("setupState"),
  saveSetup: call("saveSetup"),
  setOpenAtLogin: call("setOpenAtLogin"),
  testNotification: call("testNotification"),
  openNotificationSettings: call("openNotificationSettings"),
  find: call("find"),
  closeFind: call("closeFind"),
  onChanged(listener) {
    ipcRenderer.on(PAGES_CHANGED, () => listener());
  },
  onFind(listener) {
    ipcRenderer.on(PAGES_FIND, (_event, news: FindNews) => listener(news));
  },
  dismissSignInBar() {
    void ipcRenderer.invoke(PAGES_CHANNEL + "dismissSignInBar");
  },
  retryServer() {
    void ipcRenderer.invoke(PAGES_CHANNEL + "retryServer");
  },
  openOldDataGuide() {
    void ipcRenderer.invoke(PAGES_CHANNEL + "openOldDataGuide");
  },
};

contextBridge.exposeInMainWorld("quaditPages", api);
