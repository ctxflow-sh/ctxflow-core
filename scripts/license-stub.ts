// Stub of the license server, for development and tests. Never part of the image.
// A real HTTP server (node:http) with `POST /v1/activate` and `POST /v1/renew` as in shared/license.ts,
// signing with an Ed25519 key that is passed in (`--private-key <base64url PKCS#8 DER>`) or made at start.
// A second server (the control port) stays up when the license endpoints are stopped.
// Usage: node scripts/license-stub.ts [--port 0] [--control-port 0] [--private-key <key>]
// First stdout line (JSON): { port, controlPort, kid, publicKey }.
import {
  createHash,
  createHmac,
  createPrivateKey,
  createPublicKey,
  generateKeyPairSync,
  randomBytes,
  sign,
  type KeyObject,
} from "node:crypto";
import {
  createServer,
  type IncomingMessage,
  type Server,
  type ServerResponse,
} from "node:http";
import { parseArgs } from "node:util";
import canonicalize from "canonicalize";
import { z } from "zod";
import {
  CERT_SIGNING_PREFIX,
  activateRequestSchema,
  renewRequestSchema,
} from "../shared/license.ts";

const DAY = 86_400;

const { values: args } = parseArgs({
  options: {
    port: { type: "string", default: "0" },
    "control-port": { type: "string", default: "0" },
    "private-key": { type: "string" },
  },
});

const privateKey: KeyObject =
  args["private-key"] === undefined
    ? generateKeyPairSync("ed25519").privateKey
    : createPrivateKey({
        key: Buffer.from(args["private-key"], "base64url"),
        format: "der",
        type: "pkcs8",
      });
const rawPublic = Buffer.from(
  createPublicKey(privateKey).export({ format: "jwk" }).x ?? "",
  "base64url",
);
const kid = createHash("sha256").update(rawPublic).digest("hex").slice(0, 16);
const secret = randomBytes(32);

/** A license of the stub. */
interface License {
  id: string;
  plan: string;
  features: string[];
  maxInstances: number;
  /** Epoch seconds. */
  subEnd: number;
  cancelled: boolean;
  /** Bound instances; `counter` is the index of the newest renewal token issued to the instance. */
  instances: Map<string, { counter: number }>;
}

const licenses = new Map<string, License>();
const activationTokens = new Map<string, string>();
const requests: {
  path: string;
  fields: string[];
  token?: string;
  key?: string;
}[] = [];
let clockOffset = 0;
let dropNext = false;

const serverNow = (): number => Math.floor(Date.now() / 1000) + clockOffset;

/** Renewal token n of an instance: HMAC(license, instance, counter). The stub keeps no plain text. */
function tokenFor(
  license: License,
  instanceId: string,
  counter: number,
): string {
  return createHmac("sha256", secret)
    .update(`${license.id}|${instanceId}|${counter}`)
    .digest("base64url");
}

/** Signs a cert for `instanceId`: `exp = min(now + 30 d, sub_end)`. */
function certFor(license: License, instanceId: string): string {
  const now = serverNow();
  const exp = Math.min(now + 30 * DAY, license.subEnd);
  const payload = {
    v: 1,
    license_id: license.id,
    mode: "self_hosted",
    instance_id: instanceId,
    plan: license.plan,
    features: license.features,
    limits: {},
    iat: Math.min(now, exp),
    exp,
    sub_end: license.subEnd,
  };
  const message = Buffer.from(
    CERT_SIGNING_PREFIX + (canonicalize(payload) ?? ""),
  );
  return JSON.stringify({
    payload,
    signatures: [
      {
        alg: "Ed25519",
        kid,
        sig: sign(null, message, privateKey).toString("base64url"),
      },
    ],
  });
}

function reply(res: ServerResponse, status: number, body: unknown): void {
  res.writeHead(status, { "content-type": "application/json" });
  res.end(JSON.stringify(body));
}

async function readJson(req: IncomingMessage): Promise<unknown> {
  const chunks: Buffer[] = [];
  for await (const chunk of req) chunks.push(chunk as Buffer);
  const text = Buffer.concat(chunks).toString("utf8");
  return text === "" ? {} : (JSON.parse(text) as unknown);
}

/** Sends the grant, or (after `drop-next`) closes the connection once the request was processed. */
function grant(
  res: ServerResponse,
  license: License,
  instanceId: string,
  counter: number,
): void {
  if (dropNext) {
    dropNext = false;
    res.socket?.destroy();
    return;
  }
  reply(res, 200, {
    cert: certFor(license, instanceId),
    renewal_token: tokenFor(license, instanceId, counter),
    server_time: serverNow(),
  });
}

function activate(res: ServerResponse, body: unknown): void {
  const parsed = activateRequestSchema.safeParse(body);
  if (!parsed.success) return reply(res, 400, { error: "bad_request" });
  const request = parsed.data;
  const key =
    "key" in request
      ? request.key
      : activationTokens.get(request.activation_token);
  const license = key === undefined ? undefined : licenses.get(key);
  if (license === undefined) return reply(res, 401, { error: "invalid" });
  if (license.cancelled) return reply(res, 410, { error: "cancelled" });
  let bound = license.instances.get(request.instance_id);
  if (bound === undefined) {
    if (license.instances.size >= license.maxInstances) {
      return reply(res, 409, { error: "max_instances" });
    }
    bound = { counter: 0 };
    license.instances.set(request.instance_id, bound);
  }
  grant(res, license, request.instance_id, bound.counter);
}

/**
 * Renewal with acknowledge-by-use rotation: the tokens of counter n (newest) and n-1 are valid. Presenting
 * n acknowledges it and issues n+1; presenting n-1 (the answer was lost) gets n again.
 */
function renew(res: ServerResponse, body: unknown): void {
  const parsed = renewRequestSchema.safeParse(body);
  if (!parsed.success) return reply(res, 400, { error: "bad_request" });
  const { renewal_token: token, instance_id: instanceId } = parsed.data;
  for (const license of licenses.values()) {
    const bound = license.instances.get(instanceId);
    if (bound === undefined) continue;
    if (token === tokenFor(license, instanceId, bound.counter)) {
      if (license.cancelled) return reply(res, 410, { error: "cancelled" });
      bound.counter += 1;
      return grant(res, license, instanceId, bound.counter);
    }
    if (
      bound.counter > 0 &&
      token === tokenFor(license, instanceId, bound.counter - 1)
    ) {
      if (license.cancelled) return reply(res, 410, { error: "cancelled" });
      return grant(res, license, instanceId, bound.counter);
    }
  }
  reply(res, 401, { error: "invalid" });
}

const licenseServer = createServer((req, res) => {
  void (async () => {
    try {
      if (req.method !== "POST") return reply(res, 405, {});
      const body = await readJson(req);
      const path = req.url ?? "";
      requests.push({
        path,
        fields:
          typeof body === "object" && body !== null ? Object.keys(body) : [],
        token:
          typeof body === "object" && body !== null && "renewal_token" in body
            ? String(body.renewal_token)
            : undefined,
        key:
          typeof body === "object" && body !== null && "key" in body
            ? String(body.key)
            : undefined,
      });
      if (path === "/v1/activate") return activate(res, body);
      if (path === "/v1/renew") return renew(res, body);
      reply(res, 404, {});
    } catch {
      reply(res, 400, { error: "bad_request" });
    }
  })();
});

const licenseBody = z.object({
  key: z.string().min(1),
  plan: z.string().min(1).optional(),
  features: z.array(z.string()).optional(),
  max_instances: z.number().int().positive().optional(),
  /** Epoch seconds. */
  sub_end: z.number().int().positive().optional(),
});

const controlServer = createServer((req, res) => {
  void (async () => {
    try {
      const path = req.url ?? "";
      if (req.method === "GET" && path === "/control/requests") {
        return reply(res, 200, requests);
      }
      const body = await readJson(req);
      if (path === "/control/license") {
        const input = licenseBody.parse(body);
        const known = licenses.get(input.key);
        licenses.set(input.key, {
          id: known?.id ?? `lic_${randomBytes(6).toString("hex")}`,
          plan: input.plan ?? known?.plan ?? "plan_a",
          features: input.features ?? known?.features ?? [],
          maxInstances: input.max_instances ?? known?.maxInstances ?? 3,
          subEnd: input.sub_end ?? known?.subEnd ?? serverNow() + 365 * DAY,
          cancelled: known?.cancelled ?? false,
          instances: known?.instances ?? new Map(),
        });
        return reply(res, 200, {});
      }
      if (path === "/control/cancel") {
        const { key } = z.object({ key: z.string() }).parse(body);
        const license = licenses.get(key);
        if (license === undefined) return reply(res, 404, {});
        license.cancelled = true;
        return reply(res, 200, {});
      }
      if (path === "/control/bind") {
        const input = z
          .object({ key: z.string(), instance_id: z.string() })
          .parse(body);
        licenses
          .get(input.key)
          ?.instances.set(input.instance_id, { counter: 0 });
        return reply(res, 200, {});
      }
      if (path === "/control/activation-token") {
        const { key } = z.object({ key: z.string() }).parse(body);
        const token = randomBytes(24).toString("base64url");
        activationTokens.set(token, key);
        return reply(res, 200, { activation_token: token });
      }
      if (path === "/control/clock") {
        clockOffset = z
          .object({ offset_seconds: z.number().int() })
          .parse(body).offset_seconds;
        return reply(res, 200, {});
      }
      if (path === "/control/clear-requests") {
        requests.length = 0;
        return reply(res, 200, {});
      }
      if (path === "/control/drop-next") {
        dropNext = true;
        return reply(res, 200, {});
      }
      if (path === "/control/stop") {
        await close(licenseServer);
        return reply(res, 200, {});
      }
      if (path === "/control/start") {
        await listen(licenseServer, port);
        return reply(res, 200, {});
      }
      reply(res, 404, {});
    } catch {
      reply(res, 400, { error: "bad_request" });
    }
  })();
});

function listen(server: Server, at: number): Promise<void> {
  return new Promise((resolve, reject) => {
    server.once("error", reject);
    server.listen(at, "127.0.0.1", () => {
      server.off("error", reject);
      resolve();
    });
  });
}

function close(server: Server): Promise<void> {
  return new Promise((resolve) => {
    server.closeAllConnections();
    server.close(() => resolve());
  });
}

function portOf(server: Server): number {
  const address = server.address();
  return typeof address === "object" && address !== null ? address.port : 0;
}

await listen(licenseServer, Number(args.port));
const port = portOf(licenseServer);
await listen(controlServer, Number(args["control-port"]));
console.log(
  JSON.stringify({
    port,
    controlPort: portOf(controlServer),
    kid,
    publicKey: rawPublic.toString("base64url"),
  }),
);
