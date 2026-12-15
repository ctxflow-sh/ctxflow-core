import { spawn, type ChildProcess } from "node:child_process";
import { createInterface } from "node:readline";
import { z } from "zod";

const readyLine = z.object({
  port: z.number(),
  controlPort: z.number(),
  kid: z.string(),
  publicKey: z.string(),
});

/** One call the stub received: its path, the names of the body fields, and the renewal token if any. */
export interface StubRequest {
  path: string;
  fields: string[];
  token?: string;
  /** The license key of an activation by key. */
  key?: string;
}

/** The license-server stub (`scripts/license-stub.ts`) running as its own process, and its control API. */
export interface LicenseStub {
  /** Base URL of `/v1/activate` and `/v1/renew`. */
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

/** Starts the stub with a fresh signing key and waits for its ready line. */
export async function startLicenseStub(): Promise<LicenseStub> {
  const child = spawn("node", ["scripts/license-stub.ts"], {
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
          }),
        )
        .parse(await (await fetch(`${control}/control/requests`)).json()),
    process: child,
  };
}
