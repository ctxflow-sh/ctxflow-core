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

/** Which server the integration suite runs against: `CTXFLOW_IT_SERVER=go` selects the Go binary. */
export function itServer(): "ts" | "go" {
  const value = process.env.CTXFLOW_IT_SERVER ?? "ts";
  if (value === "" || value === "ts") return "ts";
  if (value === "go") return "go";
  throw new Error(`CTXFLOW_IT_SERVER must be "ts" or "go", got "${value}"`);
}

/** The `go/` module directory. */
export const GO_DIR = resolve(fileURLToPath(import.meta.url), "../../../go");

/** The binary of the Go server; `CTXFLOW_IT_GO_BIN` overrides the default `go/bin/ctxflow`. */
export function goBinaryPath(): string {
  return resolve(GO_DIR, process.env.CTXFLOW_IT_GO_BIN || "bin/ctxflow");
}

/** Command and arguments that start the server under test: `node .output/server/index.mjs` or `ctxflow serve`. */
export function serverCommand(): [command: string, args: string[]] {
  return itServer() === "go"
    ? [goBinaryPath(), ["serve"]]
    : ["node", [".output/server/index.mjs"]];
}

/** The built Nitro server running as a child process against the test database. */
export interface RunningServer {
  baseUrl: string;
  process: ChildProcess;
  /** The last 64 KB the server wrote to stdout (its JSON log lines), for a test that reads a logged link. */
  output: () => string;
}

/**
 * Environment of the built server as the app role (`appUrl`) on `port`, signing sessions with
 * `authSecret`. Allowlisted: a test runner may set `TEST`, which Nitro reads as "test mode" and so
 * never starts its scheduled tasks (the sweeps); the server under test must run as in
 * production.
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
    BETTER_AUTH_SECRET: authSecret,
    BETTER_AUTH_URL: `http://127.0.0.1:${port}`,
    CTXFLOW_MAIL_TRANSPORT: "log",
    CTXFLOW_AUTH_METHODS: "magic-link",
    ...extraEnv,
  };
}

/**
 * Starts the built server (`.output`, or the Go binary when `CTXFLOW_IT_SERVER=go`) as the app role (`appUrl`), signing sessions with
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
