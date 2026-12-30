// A Quadit server of its own: the binary `make build` made, on a free port,
// with a new empty data directory. The global set-up starts the one the
// whole run shares; a test that changes the install as a whole (a setting
// every sign-in is held to) starts one for itself.

import { type ChildProcess, spawn } from "node:child_process";
import { existsSync } from "node:fs";
import { mkdir, mkdtemp, realpath, rm, writeFile } from "node:fs/promises";
import { createServer } from "node:net";
import { tmpdir } from "node:os";
import { delimiter, join } from "node:path";
import { BINARY } from "./run";

export interface Server {
  /** Where it answers: http://HOST:PORT. */
  url: string;
  /** Its temporary directory: the data, and room for a run's files. */
  dir: string;
  /** Stops it, as a quit does or, with SIGKILL, as a crash does, and starts it again on the same data and address. */
  restart(signal?: "SIGTERM" | "SIGKILL"): Promise<void>;
  /** Stops it, leaves its log in logDir when one is given, and removes the directory. */
  stop(logDir?: string): Promise<void>;
}

/**
 * Starts a server and waits until it answers. host is the name it is reached
 * by: 127.0.0.1, or localhost where passkeys are used, which need a name.
 * pathFirst is a folder put first on its PATH: where the agents' stand-in
 * program is, which the server finds as claude, codex and agy (agents.ts).
 */
export async function startServer(
  host: "127.0.0.1" | "localhost" = "127.0.0.1",
  { pathFirst }: { pathFirst?: string } = {},
): Promise<Server> {
  if (!existsSync(BINARY)) {
    throw new Error(`No Quadit binary at ${BINARY}. Build it first: make build (or run the suite with make e2e).`);
  }
  // As the system names it, with no link in its way (macOS's /var is one): the agents' folders must be.
  const dir = await realpath(await mkdtemp(join(tmpdir(), "quadit-e2e-")));
  const port = await freePort();
  const url = `http://${host}:${port}`;
  let log = "";
  const start = () => {
    const server = spawn(
      BINARY,
      ["serve", "--listen", `127.0.0.1:${port}`, "--data", join(dir, "data"), "--url", url],
      {
        stdio: ["ignore", "ignore", "pipe"],
        // Nothing from the shell that started the run may point it elsewhere.
        env: {
          PATH: [pathFirst, process.env.PATH ?? ""].filter(Boolean).join(delimiter),
          HOME: dir,
          QUADIT_CONFIG: join(dir, "cli.json"),
        },
      },
    );
    server.stderr?.on("data", (chunk: Buffer) => (log += chunk.toString()));
    return server;
  };
  let server = start();
  const stop = async (logDir?: string) => {
    await stopServer(server);
    if (logDir) {
      // Beside the traces, for a failure that started on the server.
      await mkdir(logDir, { recursive: true });
      await writeFile(join(logDir, "quadit-server.log"), log);
    }
    await rm(dir, { recursive: true, force: true });
  };
  try {
    await waitUntilUp(url, server, () => log);
  } catch (err) {
    await stop();
    throw err;
  }
  const restart = async (signal: "SIGTERM" | "SIGKILL" = "SIGTERM") => {
    await stopServer(server, signal);
    server = start();
    await waitUntilUp(url, server, () => log);
  };
  return { url, dir, restart, stop };
}

/** A port nothing listens on now. */
function freePort(): Promise<number> {
  return new Promise((done, fail) => {
    const probe = createServer();
    probe.unref();
    probe.on("error", fail);
    probe.listen(0, "127.0.0.1", () => {
      const address = probe.address();
      probe.close(() => (typeof address === "object" && address ? done(address.port) : fail(new Error("no port"))));
    });
  });
}

async function waitUntilUp(url: string, server: ChildProcess, log: () => string) {
  const until = Date.now() + 20_000;
  while (Date.now() < until) {
    if (server.exitCode !== null) throw new Error(`quadit serve exited (${server.exitCode}):\n${log()}`);
    try {
      if ((await fetch(`${url}/readyz`)).ok) return;
    } catch {
      // not listening yet
    }
    await new Promise((wait) => setTimeout(wait, 100));
  }
  throw new Error(`quadit serve did not answer on ${url} within 20 s:\n${log()}`);
}

async function stopServer(server: ChildProcess, signal: "SIGTERM" | "SIGKILL" = "SIGTERM") {
  if (server.exitCode !== null || server.signalCode !== null) return;
  const exited = new Promise((done) => server.once("exit", done));
  server.kill(signal);
  const killed = setTimeout(() => server.kill("SIGKILL"), 5_000);
  await exited;
  clearTimeout(killed);
}
