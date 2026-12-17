import { spawn, type ChildProcess } from "node:child_process";
import { readFileSync, readdirSync, readlinkSync } from "node:fs";
import { createServer, connect } from "node:net";
import { describe, expect, inject, it } from "vitest";
import { builtServerEnv } from "../support/server.ts";
import postgres from "postgres";
import { AUTH_SECRET, seedSession, seedTenant } from "./seed.ts";

/** Variables to set (a string) or remove (`undefined`) on top of the working test configuration. */
type Overrides = Readonly<Record<string, string | undefined>>;

const sleep = (ms: number): Promise<void> =>
  new Promise((resolve) => setTimeout(resolve, ms));

/** Ports handed out by this file: no two concurrent cases ever share one. */
const reservedPorts = new Set<number>();

async function freePort(): Promise<number> {
  for (;;) {
    const port = await new Promise<number>((resolve, reject) => {
      const probe = createServer();
      probe.once("error", reject);
      probe.listen(0, () => {
        const address = probe.address();
        const picked =
          typeof address === "object" && address ? address.port : 0;
        probe.close(() => resolve(picked));
      });
    });
    if (!reservedPorts.has(port)) {
      reservedPorts.add(port);
      return port;
    }
  }
}

/** True when something accepts a TCP connection on `port`. */
function accepts(port: number): Promise<boolean> {
  return new Promise((resolve) => {
    const socket = connect({ port, host: "127.0.0.1" });
    socket.once("connect", () => {
      socket.destroy();
      resolve(true);
    });
    socket.once("error", () => resolve(false));
  });
}

/** Inodes of the sockets in LISTEN state on `port` (Linux `/proc/net/tcp*`), or undefined without procfs. */
function listenInodes(port: number): Set<string> | undefined {
  const inodes = new Set<string>();
  const hexPort = port.toString(16).toUpperCase().padStart(4, "0");
  try {
    for (const table of ["/proc/net/tcp", "/proc/net/tcp6"]) {
      for (const line of readFileSync(table, "utf8").split("\n").slice(1)) {
        const f = line.trim().split(/\s+/);
        // f[1] local address, f[3] state (0A = LISTEN), f[9] inode
        if (
          f[3] === "0A" &&
          f[1]?.endsWith(`:${hexPort}`) &&
          f[9] !== undefined
        ) {
          inodes.add(f[9]);
        }
      }
    }
  } catch {
    return undefined;
  }
  return inodes;
}

/** True when process `pid` holds one of the socket `inodes`; undefined when its fds cannot be read. */
function holdsSocket(pid: number, inodes: Set<string>): boolean | undefined {
  try {
    return readdirSync(`/proc/${pid}/fd`).some((fd) => {
      try {
        const m = /^socket:\[(\d+)\]$/.exec(
          readlinkSync(`/proc/${pid}/fd/${fd}`),
        );
        return m?.[1] !== undefined && inodes.has(m[1]);
      } catch {
        return false;
      }
    });
  } catch {
    return undefined;
  }
}

/** True when the child `pid` itself listens on `port` (a server of another case or tester on that port does not count). */
async function listening(
  port: number,
  pid: number | undefined,
): Promise<boolean> {
  if (!(await accepts(port))) return false;
  const inodes = listenInodes(port);
  if (inodes === undefined || pid === undefined) return true;
  return holdsSocket(pid, inodes) ?? true;
}

interface Started {
  child: ChildProcess;
  port: number;
  /** stdout and stderr so far. */
  output: () => string;
  /** Resolves with the exit code (null when killed by a signal). */
  exited: Promise<number | null>;
  /** True once the process has exited. */
  hasExited: () => boolean;
}

/** Starts the built server with the test configuration changed by `overrides`. */
async function start(
  overrides: Overrides,
  appUrl: string = inject("appUrl"),
): Promise<Started> {
  const port = await freePort();
  const merged: Record<string, string | undefined> = {
    ...builtServerEnv(appUrl, AUTH_SECRET, port),
    ...overrides,
  };
  const env = Object.fromEntries(
    Object.entries(merged).filter(
      (entry): entry is [string, string] => entry[1] !== undefined,
    ),
  );
  const child = spawn("node", [".output/server/index.mjs"], {
    stdio: ["ignore", "pipe", "pipe"],
    env,
  });
  let output = "";
  const collect = (chunk: Buffer): void => {
    output = (output + chunk.toString()).slice(-65536);
  };
  child.stdout?.on("data", collect);
  child.stderr?.on("data", collect);
  let done = false;
  const exited = new Promise<number | null>((resolve) => {
    child.once("exit", (code) => {
      done = true;
      resolve(code);
    });
  });
  return { child, port, output: () => output, exited, hasExited: () => done };
}

/** Stops a server and waits (bounded) until its process is gone. */
async function stop(s: Started): Promise<void> {
  if (s.hasExited()) return;
  s.child.kill("SIGTERM");
  const gone = await Promise.race([
    s.exited.then(() => true),
    sleep(10_000).then(() => false),
  ]);
  if (!gone) {
    s.child.kill("SIGKILL");
    await s.exited;
  }
}

/** True when the process died because its port was taken between `freePort` and `listen`. */
const portClash = (s: Started): boolean => s.output().includes("EADDRINUSE");

/**
 * Starts the server with a configuration it must refuse. Returns the exit code, the output and
 * whether the port ever accepted a connection before the process was gone.
 */
async function refused(
  overrides: Overrides,
  appUrl?: string,
): Promise<{ code: number | null; output: string; everListened: boolean }> {
  for (let attempt = 1; ; attempt++) {
    const s = await start(overrides, appUrl);
    let everListened = false;
    const deadline = Date.now() + 30_000;
    try {
      while (!s.hasExited() && Date.now() < deadline) {
        if (await listening(s.port, s.child.pid)) everListened = true;
        await sleep(100);
      }
      if (!s.hasExited()) throw new Error("the server did not exit in 30 s");
      const code = await s.exited;
      if (portClash(s) && attempt < 3) continue;
      return { code, output: s.output(), everListened };
    } finally {
      await stop(s);
    }
  }
}

/** Starts the server with a valid configuration, runs `body` against it and stops it. */
async function running<T>(
  overrides: Overrides,
  body: (baseUrl: string, output: () => string) => Promise<T>,
  appUrl?: string,
): Promise<T> {
  for (let attempt = 1; ; attempt++) {
    const s = await start(overrides, appUrl);
    try {
      const baseUrl = `http://127.0.0.1:${s.port}`;
      for (let i = 0; i < 120; i++) {
        if (s.hasExited()) {
          if (portClash(s) && attempt < 3) break;
          throw new Error(`the server exited: ${s.output().slice(-2000)}`);
        }
        const ok = await fetch(`${baseUrl}/api/v1/health`)
          .then((r) => r.status === 200)
          .catch(() => false);
        if (ok) return await body(baseUrl, s.output);
        await sleep(500);
      }
      if (!s.hasExited()) throw new Error("the server did not become healthy");
    } finally {
      await stop(s);
    }
  }
}

const LONG_SECRET = "x".repeat(40);

/** Each row: a configuration the README / .env.example says the server refuses, and the variable the message must name. */
const REFUSED: { name: string; overrides: Overrides; mentions: string }[] = [
  {
    name: "BETTER_AUTH_SECRET missing (required)",
    overrides: { BETTER_AUTH_SECRET: undefined },
    mentions: "BETTER_AUTH_SECRET",
  },
  {
    name: "BETTER_AUTH_SECRET shorter than 32 characters",
    overrides: { BETTER_AUTH_SECRET: "x".repeat(31) },
    mentions: "BETTER_AUTH_SECRET",
  },
  {
    name: "BETTER_AUTH_URL missing (a built server requires it)",
    overrides: { BETTER_AUTH_URL: undefined },
    mentions: "BETTER_AUTH_URL",
  },
  {
    name: "BETTER_AUTH_URL not an absolute URL",
    overrides: { BETTER_AUTH_URL: "app.example.com" },
    mentions: "BETTER_AUTH_URL",
  },
  {
    name: "BETTER_AUTH_URL over plain http on a non-localhost host",
    overrides: { BETTER_AUTH_URL: "http://app.example.com" },
    mentions: "BETTER_AUTH_URL",
  },
  {
    name: "magic-link enabled with no mail transport",
    overrides: {
      CTXFLOW_AUTH_METHODS: "magic-link",
      CTXFLOW_MAIL_TRANSPORT: undefined,
      CTXFLOW_SMTP_URL: undefined,
    },
    mentions: "CTXFLOW_AUTH_METHODS",
  },
  {
    name: "CTXFLOW_DATABASE_URL missing (required)",
    overrides: { CTXFLOW_DATABASE_URL: undefined },
    mentions: "CTXFLOW_DATABASE_URL",
  },
  {
    name: "CTXFLOW_LEGAL_TERMS_URL that is not an http(s) URL",
    overrides: {
      CTXFLOW_LEGAL_TERMS_URL: "ftp://example.com/terms",
      CTXFLOW_LEGAL_TERMS_VERSION: "1",
    },
    mentions: "CTXFLOW_LEGAL_TERMS_URL",
  },
  {
    name: "CTXFLOW_LEGAL_PRIVACY_URL that is not an http(s) URL",
    overrides: { CTXFLOW_LEGAL_PRIVACY_URL: "not a url" },
    mentions: "CTXFLOW_LEGAL_PRIVACY_URL",
  },
  {
    name: "CTXFLOW_LEGAL_TERMS_URL without CTXFLOW_LEGAL_TERMS_VERSION",
    overrides: { CTXFLOW_LEGAL_TERMS_URL: "https://example.com/terms" },
    mentions: "CTXFLOW_LEGAL_TERMS_VERSION",
  },
  {
    name: "CTXFLOW_INGEST_STALE_HOURS not a number",
    overrides: { CTXFLOW_INGEST_STALE_HOURS: "soon" },
    mentions: "CTXFLOW_INGEST_STALE_HOURS",
  },
  {
    name: "CTXFLOW_INGEST_STALE_HOURS zero",
    overrides: { CTXFLOW_INGEST_STALE_HOURS: "0" },
    mentions: "CTXFLOW_INGEST_STALE_HOURS",
  },
  {
    name: "CTXFLOW_INGEST_STALE_HOURS negative",
    overrides: { CTXFLOW_INGEST_STALE_HOURS: "-3" },
    mentions: "CTXFLOW_INGEST_STALE_HOURS",
  },
];

describe("boot: invalid or missing configuration (README Run time, .env.example)", () => {
  it.concurrent.each(REFUSED)(
    "refuses to start: $name",
    async ({ overrides, mentions }) => {
      const result = await refused(overrides);
      expect(result.code).not.toBeNull();
      expect(result.code).not.toBe(0);
      expect(result.everListened).toBe(false);
      expect(result.output).toContain(mentions);
    },
    90_000,
  );

  it.concurrent(
    "refuses a superuser database role without CTXFLOW_ALLOW_PRIVILEGED_DB_ROLE (.env.example)",
    async () => {
      const result = await refused({}, inject("adminUrl"));
      expect(result.code).not.toBeNull();
      expect(result.code).not.toBe(0);
      // The role check is asynchronous (catalogue README: Boot and faults): the server may accept
      // connections briefly before it exits, so `everListened` is not asserted here.
      expect(result.output).toMatch(/superuser|BYPASSRLS/i);
    },
    90_000,
  );
});

describe("boot: valid configuration", () => {
  const HEALTH = /^\{"status":"ok","db":"ok"/;

  it("starts with the minimal configuration (database, secret, URL, password sign-in) and serves health (README Check)", async () => {
    await running(
      {
        CTXFLOW_AUTH_METHODS: "password",
        CTXFLOW_MAIL_TRANSPORT: undefined,
        CTXFLOW_SMTP_URL: undefined,
      },
      async (baseUrl) => {
        const res = await fetch(`${baseUrl}/api/v1/health`);
        expect(res.status).toBe(200);
        const text = await res.text();
        expect(text).toMatch(HEALTH);
        const body: unknown = JSON.parse(text);
        expect(body).toMatchObject({ status: "ok", db: "ok" });
        expect(body).toHaveProperty("semconv");
      },
    );
  }, 90_000);

  it.concurrent.each([
    {
      name: "a BETTER_AUTH_SECRET of exactly 32 characters",
      overrides: { BETTER_AUTH_SECRET: LONG_SECRET.slice(0, 32) },
      appUrl: undefined,
    },
    {
      name: "plain http when BETTER_AUTH_URL is localhost (README: https unless localhost)",
      overrides: { BETTER_AUTH_URL: "http://localhost:3999" },
      appUrl: undefined,
    },
    {
      name: "a superuser database role with CTXFLOW_ALLOW_PRIVILEGED_DB_ROLE=1 (.env.example)",
      overrides: { CTXFLOW_ALLOW_PRIVILEGED_DB_ROLE: "1" },
      appUrl: "admin",
    },
    {
      name: "a complete demo agent configuration",
      overrides: {
        CTXFLOW_DEMO_AGENT_URL: "https://demo.example.com",
        CTXFLOW_DEMO_AGENT_SECRET: LONG_SECRET,
      },
      appUrl: undefined,
    },
  ])(
    "starts with $name and serves health",
    async ({ overrides, appUrl }) => {
      await running(
        overrides,
        (baseUrl) =>
          fetch(`${baseUrl}/api/v1/health`).then((r) => {
            expect(r.status).toBe(200);
          }),
        appUrl === "admin" ? inject("adminUrl") : undefined,
      );
    },
    90_000,
  );

  it.concurrent.each([
    { name: "missing", secret: undefined },
    { name: "shorter than 32 characters", secret: "short" },
  ])(
    "demo agent URL with a secret $name: starts, warns naming CTXFLOW_DEMO_AGENT_SECRET, demo agent off (catalogue README: Boot and faults)",
    async ({ secret }) => {
      const admin = postgres(inject("adminUrl"));
      try {
        const tenant = await seedTenant(admin, "boot-demo");
        const cookie = await seedSession(admin, tenant);
        await running(
          {
            CTXFLOW_DEMO_AGENT_URL: "https://demo.example.com",
            CTXFLOW_DEMO_AGENT_SECRET: secret,
          },
          async (baseUrl, output) => {
            expect(output()).toContain("CTXFLOW_DEMO_AGENT_SECRET");
            expect(output()).toMatch(
              /"level":"warn"[^\n]*CTXFLOW_DEMO_AGENT_SECRET/,
            );
            const res = await fetch(`${baseUrl}/api/v1/demo-agent`, {
              headers: { cookie },
            });
            expect(res.status).toBe(200);
            expect(await res.json()).toMatchObject({ enabled: false });
          },
        );
      } finally {
        await admin.end();
      }
    },
    90_000,
  );
});
