import { spawn, type ChildProcess } from "node:child_process";
import { createServer } from "node:net";
import { resolve } from "node:path";
import { fileURLToPath } from "node:url";

const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms));

async function freePort(): Promise<number> {
  return new Promise((resolve, reject) => {
    const probe = createServer();
    probe.once("error", reject);
    probe.listen(0, () => {
      const address = probe.address();
      const port = typeof address === "object" && address ? address.port : 0;
      probe.close(() => resolve(port));
    });
  });
}

/** The `go/` module directory. */
export const GO_DIR = resolve(fileURLToPath(import.meta.url), "../../../../go");

/** The binary of the Go server; `CTXFLOW_IT_GO_BIN` overrides the default `go/bin/ctxflow`. */
export function goBinaryPath(): string {
  return resolve(GO_DIR, process.env.CTXFLOW_IT_GO_BIN || "bin/ctxflow");
}

/** Command and arguments that start the server under test: `ctxflow serve`. */
export function serverCommand(): [command: string, args: string[]] {
  return [goBinaryPath(), ["serve"]];
}

/** The Go server running as a child process against the test database. */
export interface RunningServer {
  baseUrl: string;
  process: ChildProcess;
  /** The last 64 KB the server wrote to stdout (its JSON log lines), for a test that reads a logged link. */
  output: () => string;
}

/**
 * Environment of the server as the app role (`appUrl`) on `port`, signing sessions with
 * `authSecret`. Allowlisted: the server under test must run as in production, whatever variables
 * the test runner has set.
 */
export function builtServerEnv(
  appUrl: string,
  authSecret: string,
  port: number,
  extraEnv: Readonly<Record<string, string>> = {},
): Record<string, string> {
  const inherited = Object.fromEntries(
    Object.entries(process.env).filter(
      (entry): entry is [string, string] =>
        entry[1] !== undefined &&
        /^(PATH|HOME|LANG|TZ|NODE_.*)$/.test(entry[0]),
    ),
  );
  return {
    ...inherited,
    NODE_ENV: "production",
    PORT: String(port),
    HOST: "127.0.0.1",
    CTXFLOW_DATABASE_URL: appUrl,
    CTXFLOW_AUTH_SECRET: authSecret,
    CTXFLOW_BASE_URL: `http://127.0.0.1:${port}`,
    CTXFLOW_MAIL_TRANSPORT: "log",
    CTXFLOW_AUTH_METHODS: "magic-link",
    // The test database is migrated by the harness: the server must not migrate at start.
    CTXFLOW_UPGRADE_MODE: "manual",
    // No test server may reach the real price hub: nothing is renewed, and nothing listens on this port.
    CTXFLOW_PRICE_LIST_REFRESH_DAYS: "0",
    CTXFLOW_HUB_URL: "http://127.0.0.1:1",
    ...extraEnv,
  };
}

/**
 * Starts the Go binary as the app role (`appUrl`), signing sessions with
 * `authSecret`, and waits until `/api/v1/health` is ok. `extraEnv` adds variables to the child.
 */
export async function startBuiltServer(
  appUrl: string,
  authSecret: string,
  extraEnv: Readonly<Record<string, string>> = {},
): Promise<RunningServer> {
  const port = await freePort();
  const baseUrl = `http://127.0.0.1:${port}`;
  const child = spawn(...serverCommand(), {
    stdio: ["ignore", "pipe", "inherit"],
    env: builtServerEnv(appUrl, authSecret, port, extraEnv),
  });
  let output = "";
  child.stdout?.on("data", (chunk: Buffer) => {
    output = (output + chunk.toString()).slice(-65536);
  });
  for (let i = 0; i < 240; i++) {
    const ok = await fetch(`${baseUrl}/api/v1/health`)
      .then(
        async (r) => ((await r.json()) as { status?: string }).status === "ok",
      )
      .catch(() => false);
    if (ok) return { baseUrl, process: child, output: () => output };
    await sleep(500);
  }
  child.kill("SIGTERM");
  throw new Error("the server did not become healthy");
}
