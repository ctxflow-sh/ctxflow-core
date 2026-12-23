import { execFileSync, spawn, type ChildProcess } from "node:child_process";
import { mkdirSync } from "node:fs";
import { homedir } from "node:os";
import { join, resolve } from "node:path";
import { createInterface } from "node:readline";
import { fileURLToPath } from "node:url";
import { z } from "zod";

const readyLine = z.object({
  port: z.number(),
  controlPort: z.number(),
  kid: z.string(),
  publicKey: z.string(),
});

/** One call the stub received: its path, the names of the body fields, the renewal token if any and, for a version check, the body. */
export interface StubRequest {
  path: string;
  fields: string[];
  token?: string;
  /** The license key of an activation by key. */
  key?: string;
  /** The received body of a version check, with its values. */
  body?: Record<string, unknown>;
}

/** The license-server stub (Go, `go/integration/cmd/licensestub`) running as its own process, and its control API. */
export interface LicenseStub {
  /** Base URL of `/v1/activate`, `/v1/renew` and `/v1/version-check`. */
  baseUrl: string;
  kid: string;
  publicKey: string;
  /** Base URL of the control API (`/control/...`). */
  controlUrl: string;
  /** POSTs to a control endpoint (`/control/...`) and returns its JSON answer. */
  control: (path: string, body?: unknown) => Promise<unknown>;
  /** Every license call received so far. */
  requests: () => Promise<StubRequest[]>;
  process: ChildProcess;
}

const GO_DIR = resolve(fileURLToPath(import.meta.url), "../../../../go");
let stubBinary: string | undefined;

/** Builds the stub once per process (GOTMPDIR and GOCACHE default under ~/.cache, as the stack setup does). */
function buildStub(): string {
  if (stubBinary !== undefined) return stubBinary;
  const cache = join(homedir(), ".cache");
  const goTmp = process.env.GOTMPDIR ?? join(cache, "go-tmp");
  mkdirSync(goTmp, { recursive: true });
  const out = join(GO_DIR, "bin", "licensestub");
  execFileSync("go", ["build", "-o", out, "./cmd/licensestub"], {
    cwd: join(GO_DIR, "integration"),
    stdio: "inherit",
    env: {
      ...process.env,
      GOTMPDIR: goTmp,
      GOCACHE: process.env.GOCACHE ?? join(cache, "go-build"),
    },
  });
  stubBinary = out;
  return out;
}

/** Starts the stub with a fresh signing key and waits for its ready line. */
export async function startLicenseStub(): Promise<LicenseStub> {
  const child = spawn(buildStub(), [], {
    stdio: ["ignore", "pipe", "inherit"],
  });
  const first = await new Promise<string>((resolve, reject) => {
    const lines = createInterface({ input: child.stdout });
    lines.once("line", resolve);
    child.once("exit", () => reject(new Error("license stub exited at start")));
  });
  const ready = readyLine.parse(JSON.parse(first));
  const control = `http://127.0.0.1:${ready.controlPort}`;
  return {
    baseUrl: `http://127.0.0.1:${ready.port}`,
    kid: ready.kid,
    publicKey: ready.publicKey,
    controlUrl: control,
    control: async (path, body = {}) => {
      const res = await fetch(`${control}${path}`, {
        method: "POST",
        body: JSON.stringify(body),
      });
      if (!res.ok) throw new Error(`stub ${path} -> ${res.status}`);
      return (await res.json()) as unknown;
    },
    requests: async () =>
      z
        .array(
          z.object({
            path: z.string(),
            fields: z.array(z.string()),
            token: z.string().optional(),
            key: z.string().optional(),
            body: z.record(z.string(), z.unknown()).optional(),
          }),
        )
        .parse(await (await fetch(`${control}/control/requests`)).json()),
    process: child,
  };
}
