import { spawn, type ChildProcess } from "node:child_process";
import { createServer } from "node:net";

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

/** The built Nuxt server running as a child process against the test database. */
export interface RunningServer {
  baseUrl: string;
  process: ChildProcess;
}

/**
 * Environment of the built server as the app role (`appUrl`) on `port`, signing sessions with
 * `authSecret`. Allowlisted: a test runner may set `TEST`, which Nitro reads as "test mode" and so
 * never starts its scheduled tasks (the normalize sweep); the server under test must run as in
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
    ...extraEnv,
  };
}

/**
 * Starts the built server (`.output`) as the app role (`appUrl`), signing sessions with
 * `authSecret`, and waits until `/api/health` is ok. `extraEnv` adds variables to the child.
 */
export async function startBuiltServer(
  appUrl: string,
  authSecret: string,
  extraEnv: Readonly<Record<string, string>> = {},
): Promise<RunningServer> {
  const port = await freePort();
  const baseUrl = `http://127.0.0.1:${port}`;
  const child = spawn("node", [".output/server/index.mjs"], {
    stdio: ["ignore", "ignore", "inherit"],
    env: builtServerEnv(appUrl, authSecret, port, extraEnv),
  });
  for (let i = 0; i < 240; i++) {
    const ok = await fetch(`${baseUrl}/api/health`)
      .then(
        async (r) => ((await r.json()) as { status?: string }).status === "ok",
      )
      .catch(() => false);
    if (ok) return { baseUrl, process: child };
    await sleep(500);
  }
  child.kill("SIGTERM");
  throw new Error("the Nuxt server did not become healthy");
}
