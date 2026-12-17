// The app's start: no switches that open it to other programs
// (switches.ts), one running copy, the quadit:// scheme, and the parts
// put together: the servers (servers.ts), their windows
// (server-windows.ts), what the windows' pages publish and are asked
// (requests.ts), the first run (first-run.ts), the app's own pages
// (app-pages.ts: the server list, setup, the menu-bar panel, quick capture,
// the find bar: find-bar.ts), the browser sign-in
// (handoff.ts), the menu-bar icon and its number (menu-bar.ts), the menu (menu.ts), the
// update notice (updates.ts), the server on this computer
// (local-server.ts) and the agents on this computer (runner.ts, which the
// server's pages ask about: computer.ts), both of which run while the app
// does. Started at login (login-item.ts), it opens no window.

import { execFile, spawn } from "node:child_process";
import { existsSync, readFileSync } from "node:fs";
import { hostname, userInfo } from "node:os";
import { join } from "node:path";
import { pathToFileURL } from "node:url";
import { promisify } from "node:util";
import { app, BrowserWindow, dialog, Menu, net, powerMonitor, shell, type WebContents, webContents } from "electron";
import { accountName } from "@/main/account-name";
import { AppPages } from "@/main/app-pages";
import { Capture } from "@/main/capture";
import { appendLogLine } from "@/main/child-log";
import { developmentQuadit } from "@/main/child-env";
import { Computer, forgetServersGone } from "@/main/computer";
import { stopForExit } from "@/main/exit-stop";
import { WindowUse } from "@/main/window-use";
import { systemClock } from "@/main/child-process";
import { deepLinkInArgs, parseDeepLink, SCHEME } from "@/main/deep-link";
import { FindBars } from "@/main/find-bar";
import { FirstRun } from "@/main/first-run";
import { SignInFlows } from "@/main/handoff";
import { secondStart, windowsToReopen } from "@/main/launch";
import { LocalServer, loopbackPorts } from "@/main/local-server";
import { loginItemOf, startedAtLogin } from "@/main/login-item";
import { loginShellPath } from "@/main/login-shell";
import { menuTemplate } from "@/main/menu";
import { MenuBar } from "@/main/menu-bar";
import { Panel } from "@/main/panel";
import { QuitGuard } from "@/main/quit";
import { Requests } from "@/main/requests";
import { Runner } from "@/main/runner";
import { RunnerCli, runToEnd } from "@/main/runner-cli";
import { ServerChecks } from "@/main/server-checks";
import { ServerList } from "@/main/server-list";
import { type AskingPage, ServerWindows } from "@/main/server-windows";
import { ServerStore } from "@/main/servers";
import { Settings } from "@/main/settings";
import { Setup } from "@/main/setup-page";
import { refusedSwitches } from "@/main/switches";
import { isReleasePage, type Release, UpdateWatch } from "@/main/updates";
import { BRIDGE_REQUEST } from "@/shared/bridge";

const WEBSITE = "https://agrigoryan.github.io/quadit/";
const ISSUES = "https://github.com/agrigoryan/quadit/issues";

// QUADIT_DESKTOP_DATA keeps a whole profile (servers, sessions, window
// places) in another folder: for tests, and for trying a second profile.
if (process.env.QUADIT_DESKTOP_DATA) app.setPath("userData", process.env.QUADIT_DESKTOP_DATA);

/** Links that arrive before the app has started (macOS sends the one that launched it early). */
const earlyLinks: string[] = [];
let handleLink: (link: string) => void = (link) => void earlyLinks.push(link);

const refused = app.isPackaged ? refusedSwitches(process.argv, (name) => app.commandLine.hasSwitch(name)) : [];
if (refused.length > 0) {
  process.stderr.write(`${app.name} does not start with ${refused.map((name) => `--${name}`).join(", ")}.\n`);
  app.exit(1);
} else if (!app.requestSingleInstanceLock()) {
  // Another copy runs: it receives this one's arguments (and any link in them) as second-instance.
  app.quit();
} else {
  app.on("open-url", (event, url) => {
    event.preventDefault();
    handleLink(url);
  });
  const launchLink = deepLinkInArgs(process.argv);
  if (launchLink) earlyLinks.push(launchLink);
  // Only the installed app claims the scheme: run from source it would name
  // the bare Electron binary, and a profile in another folder (a test) must
  // not take links from the installed one.
  if (app.isPackaged && !process.env.QUADIT_DESKTOP_DATA) app.setAsDefaultProtocolClient(SCHEME);
  void app.whenReady().then(start);
}

function start() {
  // The built code sits in out/ beside assets/, both inside the app (its asar when packaged).
  const outDir = __dirname;
  const pagesUrl = pathToFileURL(join(outDir, "pages") + "/").href;
  const version = app.getVersion();
  const dataDir = app.getPath("userData");
  const store = new ServerStore(join(dataDir, "servers.json"));
  const settings = new Settings(join(dataDir, "settings.json"));
  const pages = new AppPages(pagesUrl, join(outDir, "preload-pages.js"));
  const flows = new SignInFlows();

  enablePasskeys();

  // Started at login, the app opens no window: it is there for its server, its agents and its notifications.
  const showWindows = !startedAtLogin(app, process.platform, process.argv);

  // Set once the person agreed to quit with agents working (or the system shuts down): the quit is not asked again.
  let quitAgreed = false;
  // Quitting while a page uploads asks the person once (quit.ts).
  const watchingUpdates = app.isPackaged || !!process.env.QUADIT_DESKTOP_CHECK_UPDATES;
  const quitting = new QuitGuard<WebContents>({
    ask: (page) => {
      const options = {
        type: "warning" as const,
        message: "A file is still uploading.",
        detail: "If you quit now, the upload is lost.",
        buttons: ["Don't quit", "Quit"],
        defaultId: 0,
        cancelId: 0,
      };
      const win = BrowserWindow.fromWebContents(page);
      const answer = win ? dialog.showMessageBoxSync(win, options) : dialog.showMessageBoxSync(options);
      return answer === 1 ? "quit" : "stay";
    },
    stayed: () => {
      quitAgreed = false;
      windows.stayOpen();
      if (watchingUpdates) updates.start();
    },
  });

  const fetcher = (url: string, init?: RequestInit) => net.fetch(url, init);
  const checks = new ServerChecks(store, fetcher, (words) => void warn(words));
  const local = new LocalServer({
    binary: bundledQuadit(),
    dataDir: join(dataDir, "server"),
    settings,
    spawn: (binary, args, options) => spawn(binary, args, options),
    clock: systemClock,
    fetch: fetcher,
    ports: loopbackPorts,
    env: process.env,
    shellPath: loginShellPath,
  });
  // When the person last used each window (a click, a key): the app's question is not asked again after a refusal until they did.
  const used = new WindowUse();
  app.on("web-contents-created", (_event, contents) => used.watch(contents));
  const cli = new RunnerCli({
    binary: bundledQuadit(),
    env: process.env,
    shellPath: loginShellPath,
    runToEnd,
    spawn: (binary, args, options) => spawn(binary, args, options),
  });
  const runnerLog = join(dataDir, "runner.log");
  const runner = new Runner({
    cli,
    logFile: runnerLog,
    say: (line) => appendLogLine(runnerLog, line),
    // The server on this computer: served once it is proven running.
    serverReady: async (server) => {
      const here = list.localServer();
      return !here || originOf(server) !== here.origin || (await local.whenRunning()).ok;
    },
    settings,
    clock: systemClock,
  });
  const computer = new Computer<AskingPage>({
    cli,
    runner,
    settings,
    // Over the asking page's window, and never without it. Cancel is the default: Return or Escape says no.
    ask: async (page, question) => {
      const win = page.contents.isDestroyed() ? null : BrowserWindow.fromWebContents(page.contents);
      if (!win) return false;
      const { response } = await dialog.showMessageBox(win, {
        type: "question",
        message: question.message,
        detail: question.detail,
        buttons: [question.agree, "Cancel"],
        defaultId: 1,
        cancelId: 1,
      });
      return response === 0;
    },
    stillHere: (page) => page.stillHere(),
    usedSince: (page, since) => used.since(page.contents, since),
    now: () => Date.now(),
    pickFolder: async (page, project, how) => {
      const win = page.contents.isDestroyed() ? null : BrowserWindow.fromWebContents(page.contents);
      if (!win) return null;
      const picked = await dialog.showOpenDialog(win, {
        title: `The folder agents work in for ${project}`,
        message: `The folder agents work in for ${project}: ${how}`,
        buttonLabel: "Choose",
        properties: ["openDirectory", "createDirectory"],
      });
      return picked.canceled ? null : (picked.filePaths[0] ?? null);
    },
    showLog: () => shell.showItemInFolder(runnerLog),
    hostName: () => hostname().replace(/\.local$/, ""),
  });
  const loginItem = loginItemOf(app, process.platform, app.isPackaged);
  // Every way to start the browser sign-in (the bar, the server list, the
  // menu, a provider's address on the sign-in page) comes here, and only a
  // server that speaks this app's hand-off gets it.
  const signIn = (serverId: string) =>
    void checks.whyNoSignIn(serverId).then((refused) => {
      const server = store.get(serverId);
      if (refused) void warn(refused);
      else if (server) void shell.openExternal(flows.begin(server.id, server.origin, windows.waitingFor(server.id)));
    });

  let refreshMenu = () => {};
  const requests = new Requests(
    (page, message) => {
      const contents = webContents.fromId(page);
      if (!contents || contents.isDestroyed()) return false;
      contents.send(BRIDGE_REQUEST, message);
      return true;
    },
    // What a page published changed: the app's pages, and the number of what waits on the person, follow.
    () => {
      pages.changed();
      menuBar.changed();
    },
  );
  const menuBar = new MenuBar(store, {
    // A template image is drawn in the bar's own colour on macOS only; elsewhere it would stay black, unseen on a dark
    // taskbar, so Windows shows the app's own icon.
    trayIcon: join(app.getAppPath(), "assets", process.platform === "win32" ? "icon.png" : "trayTemplate.png"),
    openServer: (id) => windows.show(id),
    showServerList: () => list.show(),
    togglePanel: (tray) => panel.toggle(tray),
    summaries: () => requests.summaries(),
  });
  const windows = new ServerWindows(store, {
    version,
    bridgePreload: join(outDir, "preload-bridge.js"),
    pagesPreload: join(outDir, "preload-pages.js"),
    signInBarUrl: (serverId) => `${pagesUrl}sign-in-bar.html?server=${encodeURIComponent(serverId)}`,
    connectionErrorUrl: (words) => `${pagesUrl}connection-error.html?${new URLSearchParams(words)}`,
    signIn,
    requests,
    changed: () => refreshMenu(),
    whenReachable: (serverId) =>
      serverId === list.localServer()?.id ? local.whenRunning() : Promise.resolve({ ok: true as const }),
    signInWithoutForm: (serverId, fetch) =>
      serverId === list.localServer()?.id ? local.signInOwner(fetch) : Promise.resolve(false),
    letUnload: (contents) => quitting.letGo(contents),
    isSignedIn: (serverId, fetch) =>
      serverId === list.localServer()?.id ? local.isSignedIn(fetch) : Promise.resolve(false),
    computer: (server, page, request) => computer.handle({ origin: server.origin }, page, request),
  });
  const list = new ServerList(store, windows, pages, requests, {
    fetcher,
    checks,
    signIn,
    local,
  });
  const finds = new FindBars({ pages, windows });
  const capture = new Capture(pages, settings, requests);
  const panel = new Panel(pages, requests, {
    openCapture: () => capture.toggle(),
    agentsHere: () => {
      const { state, setup } = runner.view();
      const server = setup ? store.byOrigin(originOf(setup.server)) : undefined;
      if (!setup || !server) return null;
      return { serverId: server.id, slug: setup.workspace.slug, workspace: setup.workspace.name, state };
    },
  });
  const setup = new Setup({
    pages,
    settings,
    shortcut: () => capture.shortcut(),
    applyShortcut: () => capture.applyShortcut(),
    signedIn: () => [...new Set(requests.summaries().map((s) => s.serverId))],
    loginItem,
    loginItemChanged: () => refreshMenu(),
  });
  const run = promisify(execFile);
  const firstRun = new FirstRun({
    pages,
    settings,
    store,
    list,
    windows,
    accountName: () =>
      accountName(process.platform, userInfo().username, async (command, args) => {
        const { stdout } = await run(command, args, { timeout: 5_000, windowsHide: true });
        return stdout;
      }),
  });

  const updates = new UpdateWatch(
    join(app.getPath("userData"), "update-check.json"),
    version,
    fetcher,
    () => refreshMenu(),
    (release) => void tellAboutUpdate(release),
  );

  refreshMenu = () => {
    const front = windows.focused();
    Menu.setApplicationMenu(
      Menu.buildFromTemplate(
        menuTemplate(
          {
            appName: app.name,
            platform: process.platform,
            dev: !app.isPackaged,
            servers: store
              .list()
              .map((server) => ({ id: server.id, name: server.name, focused: server.id === front?.id })),
            serverInFront: !!front,
            update: updates.available,
            local: local.available ? { setUp: !!list.localServer(), state: local.state().kind } : null,
            openAtLogin: loginItem?.get() ?? null,
          },
          {
            showServerList: () => list.show(),
            showSetup: () => setup.show(),
            quickCapture: () => capture.toggle(),
            togglePanel: () => panel.toggle(menuBar.trayBounds()),
            openServer: (id) => windows.show(id),
            signInInFront: () => front && signIn(front.id),
            find: () => finds.show(),
            findAgain: (forward) => finds.step(forward),
            openUpdate: (release) => void tellAboutUpdate(release),
            openWebsite: () => void shell.openExternal(WEBSITE),
            reportIssue: () => void shell.openExternal(ISSUES),
            showWelcome: () => firstRun.show(),
            controlLocalServer: (control) => void list.control(control),
            showLocalServerFiles: (what) =>
              what === "log" ? shell.showItemInFolder(local.logFile) : void shell.openPath(local.dataDir),
            setOpenAtLogin: (on) => {
              loginItem?.set(on);
              refreshMenu();
              pages.changed();
            },
          },
        ),
      ),
    );
  };
  store.onChange(refreshMenu);
  app.on("browser-window-focus", refreshMenu);
  local.onChange(() => {
    refreshMenu();
    pages.changed();
    const entry = list.localServer();
    if (entry && local.state().kind === "running") {
      // Up: what it speaks is asked now, and a window that found it down tries again.
      void checks.check(entry.id);
      windows.serverStarted(entry.id);
      // Its set-up unfinished (the app quit during the first run, or an older version started it): the first run sets
      // it up, over its window, once the person has the app before them.
      void local.setupNeeded().then((needed) => needed && firstRun.show());
    }
  });
  refreshMenu();

  const handleReadyLink = (raw: string) => {
    const link = parseDeepLink(raw);
    if (!link) return;
    if (link.kind === "connect") {
      const redeemed = flows.redeem(link);
      if (redeemed.ok) windows.finishSignIn(redeemed.serverId, redeemed.finishUrl, redeemed.next);
      else void dialog.showMessageBox({ type: "warning", message: "Sign-in not finished", detail: redeemed.reason });
      return;
    }
    const server = store.byOrigin(link.server);
    if (server) windows.show(server.id, link.path);
    else void offerToAdd(link.server).then((add) => add && list.invite(link.server, link.path));
  };

  // The person opens the app and no window is on screen: their workspaces, as a start shows them, else the list.
  const reopen = () => {
    const ids = windowsToReopen(store.list());
    if (ids.length === 0) list.show();
    else for (const id of ids) windows.show(id);
  };
  app.on("second-instance", (_event, argv) => {
    const asked = secondStart(argv, { windowShown: BrowserWindow.getAllWindows().some((win) => win.isVisible()) });
    if (asked.kind === "link") handleLink(asked.link);
    else if (asked.kind === "list") reopen();
  });
  app.on("activate", () => {
    if (!BrowserWindow.getAllWindows().some((win) => win.isVisible())) reopen();
  });
  // The one stop for every way the app exits: quitting, the system shutting down, a Windows session ending.
  const exitStops = stopForExit([() => local.stopWithoutWaiting(), () => runner.stopWithoutWaiting()]);
  const exiting = () => {
    quitAgreed = true;
    exitStops();
  };
  powerMonitor.on("shutdown", exiting);
  // Windows ends a session (a log-off, a shutdown) by window: the app may be gone without a quit.
  for (const win of BrowserWindow.getAllWindows()) win.on("session-end", exiting);
  app.on("browser-window-created", (_event, win) => win.on("session-end", exiting));
  // Quitting with agents working asks first, once: the runs they work in end with the app.
  app.on("before-quit", (event) => {
    if (!quitAgreed && runner.view().state === "serving") {
      event.preventDefault();
      void runner.mayQuit(askToQuit).then((quit) => {
        if (!quit) return;
        quitAgreed = true;
        app.quit();
      });
      return;
    }
    quitting.quitBegan();
    windows.quit();
    updates.stop();
  });
  // Quitting is never held up: macOS quits this way for a logout too,
  // which waiting would cancel. The server on this computer is told to stop
  // and finishes on its own (local-server.ts). Only now that the windows
  // have closed: one may still keep the app (a page's beforeunload, during
  // an upload) after before-quit, and the server must not go under it.
  // The runner is told the same: it stops its agents' programs and reports their runs on its own (runner.ts).
  app.on("will-quit", exiting);
  // Server windows hide rather than close, so this only runs when quitting
  // or when the server list was the last window on Windows and Linux. With
  // a server on this computer, or agents serving here, the app stays, in
  // the menu bar or the tray, since they run only while the app does.
  app.on("window-all-closed", () => {
    const agents = runner.view().state;
    if (process.platform !== "darwin" && !list.localServer() && agents !== "serving" && agents !== "starting")
      app.quit();
  });
  runner.onChange(() => pages.changed());
  // The agents of the server on this computer stop with it, and start again with it.
  local.onChange(() => {
    const here = list.localServer();
    if (!here) return;
    const { kind } = local.state();
    if (kind === "running") runner.serverUp(here.origin);
    else if (kind !== "starting") void runner.serverDown(here.origin);
  });
  // A server removed from the app takes its setups' allowing with it, and the agents' on switch when it is its.
  store.onChange(() => {
    if (forgetServersGone(settings, new Set(store.list().map((server) => server.origin)))) void runner.turnOff();
  });

  // Asleep, a page's connections died quietly; awake, they are checked at once.
  powerMonitor.on("resume", () => windows.wake());
  menuBar.start();
  capture.applyShortcut();
  // Started before the windows are made, so that its window waits for it (whenReachable).
  if (list.localServer()) local.start();
  runner.startWithApp();
  const shown = windows.restore({ show: showWindows });
  // At login nothing is shown; a first run owed is shown at the next start.
  if (showWindows) {
    if (firstRun.due()) firstRun.show();
    else if (!shown) list.show();
  }
  // Servers upgrade and downgrade while the app is away: ask each again.
  void checks.checkAll();
  if (watchingUpdates) updates.start();
  // Only now that the windows are made: making one can run the system's
  // event loop, which may hand in a link, and handled then it would make
  // the server list a second time while the first is still being made.
  handleLink = handleReadyLink;
  for (const link of earlyLinks.splice(0)) handleLink(link);
}

/**
 * A link asked to open a server the app is not connected to. It is never
 * added on a link's word: the person is told and may add it themselves.
 */
async function offerToAdd(origin: string): Promise<boolean> {
  const { response } = await dialog.showMessageBox({
    type: "warning",
    message: `This app is not connected to ${origin}`,
    detail: "A link asked to open a page there. Add the server only if you know it and want to use it in this app.",
    buttons: ["Add It…", "Cancel"],
    defaultId: 1,
    cancelId: 1,
  });
  return response === 0;
}

/**
 * The quadit the app runs, as the server on this computer and as the
 * agents' runner: the one packaged in its resources (built with the web
 * app), or null without one. Run from source, QUADIT_DESKTOP_QUADIT names
 * one by its absolute path (a binary `make build` made), for tests and for
 * trying it out.
 */
function bundledQuadit(): string | null {
  if (!app.isPackaged) return developmentQuadit(process.env.QUADIT_DESKTOP_QUADIT);
  const path = packagedQuadit();
  return existsSync(path) ? path : null;
}

/** Where the packaging puts quadit in the app's resources (electron-builder.config.cjs). */
function packagedQuadit(): string {
  return join(process.resourcesPath, "bin", process.platform === "win32" ? "quadit.exe" : "quadit");
}

/** The origin of an address; "" for one that is not an address. */
function originOf(address: string): string {
  try {
    return new URL(address).origin;
  } catch {
    return "";
  }
}

/** Whether to quit all the same, with `working` agents working on this computer (null: it could not be told, they may be). */
function askToQuit(working: number | null): boolean {
  const response = dialog.showMessageBoxSync({
    type: "warning",
    message:
      working === null
        ? "Quit and stop the agents on this computer? Agents may be working."
        : working === 1
          ? "Quit and stop 1 working agent?"
          : `Quit and stop ${working} working agents?`,
    detail: "Agents on this computer run only while Quadit is open. Their runs end as interrupted.",
    buttons: ["Quit", "Cancel"],
    defaultId: 1,
    cancelId: 1,
  });
  return response === 0;
}

/** Tells the person something that went wrong or needs them, in a dialog of its own. */
async function warn(words: { title: string; detail: string }) {
  await dialog.showMessageBox({ type: "warning", message: words.title, detail: words.detail });
}

/** Says a newer version is out and how to get it; the app installs nothing itself. */
async function tellAboutUpdate(release: Release) {
  const brew =
    process.platform === "darwin" ? "\n\nInstalled with Homebrew? Run: brew upgrade --cask quadit-desktop" : "";
  const { response } = await dialog.showMessageBox({
    type: "info",
    message: `${app.name} ${release.version} is available`,
    detail: `You have ${app.getVersion()}. Download the new version from its release page.${brew}`,
    buttons: ["Download", "Later"],
    defaultId: 0,
    cancelId: 1,
  });
  if (response === 0 && isReleasePage(release.url)) void shell.openExternal(release.url);
}

/**
 * Passkeys inside the app (macOS): Touch ID passkeys kept in this Mac's
 * keychain, which needs the app signed with the keychain group its build
 * names (electron-builder.config.cjs). An unsigned build has none, so
 * passkeys stay off there and the browser sign-in is the way in. Synced
 * iCloud passkeys would need each server's domain in the app's signed
 * entitlements, which a self-hosted server cannot have.
 */
function enablePasskeys() {
  if (process.platform !== "darwin") return;
  const manifest = JSON.parse(readFileSync(join(app.getAppPath(), "package.json"), "utf8")) as {
    quaditDesktop?: { keychainAccessGroup?: string };
  };
  const group = manifest.quaditDesktop?.keychainAccessGroup;
  if (!group) return;
  app.configureWebAuthn({ touchID: { keychainAccessGroup: group, promptReason: "sign in to $1" } });
}
