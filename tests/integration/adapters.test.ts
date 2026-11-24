import {
  createPublicKey,
  generateKeyPairSync,
  verify,
  type KeyObject,
} from "node:crypto";
import postgres from "postgres";
import { afterAll, beforeAll, describe, expect, inject, it } from "vitest";
import { startServer, type RunningServer } from "./harness.ts";
import {
  AUTH_SECRET,
  seedEnvironment,
  seedSession,
  seedTenant,
  type Tenant,
} from "./seed.ts";
import type {
  AdapterVersion,
  PublishedAdaptersResponse,
  SigningKeyResponse,
  ValidateAdapterResponse,
} from "../../shared/adapters";
import { canonicalJson, type JsonValue } from "../../server/ledger/canonical";

let admin: postgres.Sql;
let server: RunningServer;
let publicKey: KeyObject;
let tenant: Tenant;
let other: Tenant;
let cookie: string;
let memberCookie: string;

/** A valid index adapter document (the spike's `unstructured` adapter in the M11 format). */
const DOCUMENT = {
  kind: "index",
  name: "unstructured",
  version: "1",
  connection: "customer_db",
  level: "N1",
  table: "public.data_chunks_unstructured",
  view: "ctxflow_observe.chunks_unstructured",
  id_column: "id",
  version_from: { column: "date_modified" },
  c1: {
    "ctxflow.source_id": {
      column: "record_locator",
      path: ["path"],
      regex: "^.*?/source/(.+)\\.[^./]+$",
    },
    "ctxflow.id_mode": { const: "unstructured" },
  },
} satisfies JsonValue;

beforeAll(async () => {
  const pair = generateKeyPairSync("ed25519");
  publicKey = createPublicKey(pair.privateKey);
  admin = postgres(inject("adminUrl"));
  tenant = await seedTenant(admin, "adp");
  other = await seedEnvironment(admin, tenant, "adp-other");
  cookie = await seedSession(admin, tenant);
  memberCookie = await seedSession(admin, tenant, AUTH_SECRET, "member");
  server = await startServer({
    CTXFLOW_ADAPTER_SIGNING_KEY: pair.privateKey
      .export({ format: "pem", type: "pkcs8" })
      .toString(),
  });
});

afterAll(async () => {
  server?.process.kill("SIGTERM");
  await admin.end();
});

/** Calls the management API as the signed-in owner of the tenant. */
function manage(
  path: string,
  method: string,
  body?: unknown,
  env: Tenant = tenant,
  as: string = cookie,
): Promise<Response> {
  const base = `/api/projects/${env.projectId}/environments/${env.environmentId}/adapters`;
  return fetch(`${server.baseUrl}${base}${path}`, {
    method,
    headers: {
      cookie: as,
      origin: server.baseUrl,
      ...(body === undefined ? {} : { "content-type": "application/json" }),
    },
    ...(body === undefined ? {} : { body: JSON.stringify(body) }),
  });
}

function listPublished(
  secret: string,
  headers: Record<string, string> = {},
): Promise<Response> {
  return fetch(`${server.baseUrl}/v1/adapters`, {
    headers: { authorization: `Bearer ${secret}`, ...headers },
  });
}

describe("adapters in the control plane (M11 T5)", () => {
  it("publishes an adapter and serves it signed through GET /v1/adapters", async () => {
    const created = await manage("", "POST", { document: DOCUMENT });
    expect(created.status).toBe(200);
    const draft = (await created.json()) as AdapterVersion;
    expect(draft.status).toBe("draft");

    const published = await manage(`/${draft.adapterId}/publish`, "POST", {
      draftId: draft.id,
      digest: draft.digest,
    });
    expect(published.status).toBe(200);
    const version = (await published.json()) as AdapterVersion;
    expect(version.status).toBe("published");
    expect(version.configVersion).toMatch(/^unstructured@1\+[0-9a-f]{16}$/);

    const res = await listPublished(tenant.secret);
    expect(res.status).toBe(200);
    const etag = res.headers.get("etag");
    expect(etag).toMatch(/^"[0-9a-f]{64}"$/);
    const body = (await res.json()) as PublishedAdaptersResponse;
    expect(body.adapters).toHaveLength(1);
    const [served] = body.adapters;
    expect(served?.configVersion).toBe(version.configVersion);
    expect(served?.signatureAlgorithm).toBe("Ed25519");
    expect(served?.schemaId).toBe("urn:ctxflow:semconv:0.1.0:adapter");
    expect(served?.document).toEqual(DOCUMENT);
    // The signature covers exactly the JCS bytes of the document.
    expect(
      verify(
        null,
        Buffer.from(canonicalJson(DOCUMENT), "utf8"),
        publicKey,
        Buffer.from(served?.signature ?? "", "base64"),
      ),
    ).toBe(true);

    const same = await listPublished(tenant.secret, {
      "if-none-match": etag ?? "",
    });
    expect(same.status).toBe(304);

    const unseen = await listPublished(other.secret);
    expect(unseen.status).toBe(200);
    expect(
      ((await unseen.json()) as PublishedAdaptersResponse).adapters,
    ).toEqual([]);

    expect((await listPublished("ctx_00000000_" + "x".repeat(43))).status).toBe(
      401,
    );
  });

  it("rejects an invalid document at publish", async () => {
    const invalid = { ...DOCUMENT, name: "broken", level: "N9" };
    const created = await manage("", "POST", { document: invalid });
    expect(created.status).toBe(200);
    const draft = (await created.json()) as AdapterVersion;
    const res = await manage(`/${draft.adapterId}/publish`, "POST", {
      draftId: draft.id,
      digest: draft.digest,
    });
    expect(res.status).toBe(422);
    const versions = (await (
      await manage(`/${draft.adapterId}/versions`, "GET")
    ).json()) as AdapterVersion[];
    expect(versions.map((v) => v.status)).toEqual(["draft"]);
  });
  it("validates without side effects, then publishes and serves a signature the public key verifies", async () => {
    const document = { ...DOCUMENT, name: "validated" };
    const created = await manage("", "POST", { document });
    const draft = (await created.json()) as AdapterVersion;
    const path = `/${draft.adapterId}/validate`;

    const bad = await manage(path, "POST", {
      document: { ...document, level: "N9" },
    });
    expect(bad.status).toBe(422);
    const body = (await bad.json()) as { data: { errors: string[] } };
    expect(body.data.errors.join("\n")).toContain("/level");

    const good = await manage(path, "POST", { document });
    expect(good.status).toBe(200);
    const ok = (await good.json()) as ValidateAdapterResponse;
    expect(ok.ok).toBe(true);
    expect(ok.digest).toBe(draft.digest);
    expect(ok.configVersion).toBe(`validated@1+${ok.digest}`);

    // Nothing changed: still one draft, never published.
    const versions = (await (
      await manage(`/${draft.adapterId}/versions`, "GET")
    ).json()) as AdapterVersion[];
    expect(versions.map((v) => [v.id, v.status])).toEqual([
      [draft.id, "draft"],
    ]);

    const published = await manage(`/${draft.adapterId}/publish`, "POST", {
      draftId: draft.id,
      digest: draft.digest,
    });
    expect(published.status).toBe(200);
    const version = (await published.json()) as AdapterVersion;
    expect(version.configVersion).toBe(ok.configVersion);

    const served = (
      (await (
        await listPublished(tenant.secret)
      ).json()) as PublishedAdaptersResponse
    ).adapters.find((a) => a.name === "validated");
    expect(served?.document).toEqual(document);

    const keyRes = await fetch(`${server.baseUrl}/api/adapters/signing-key`, {
      headers: { cookie },
    });
    expect(keyRes.status).toBe(200);
    const key = ((await keyRes.json()) as SigningKeyResponse).signingKey;
    expect(key?.algorithm).toBe("Ed25519");
    expect(key?.keyId).toBe(served?.keyId);
    expect(key?.keyId).toBe(version.keyId);
    expect(JSON.stringify(key)).not.toContain("PRIVATE");
    expect(
      verify(
        null,
        Buffer.from(canonicalJson(served?.document ?? {}), "utf8"),
        createPublicKey(key?.publicKeyPem ?? ""),
        Buffer.from(served?.signature ?? "", "base64"),
      ),
    ).toBe(true);
  });

  it("lets a member read adapters but not validate, edit or publish", async () => {
    const created = await manage("", "POST", {
      document: { ...DOCUMENT, name: "memberless" },
    });
    const draft = (await created.json()) as AdapterVersion;
    const as = (path: string, method: string, body?: unknown) =>
      manage(path, method, body, tenant, memberCookie);

    expect((await as("", "GET")).status).toBe(200);
    expect((await as(`/${draft.adapterId}/versions`, "GET")).status).toBe(200);
    const keyRes = await fetch(`${server.baseUrl}/api/adapters/signing-key`, {
      headers: { cookie: memberCookie },
    });
    expect(keyRes.status).toBe(200);

    const document = { ...DOCUMENT, name: "memberless" };
    expect(
      (await as(`/${draft.adapterId}/validate`, "POST", { document })).status,
    ).toBe(403);
    expect((await as("", "POST", { document })).status).toBe(403);
    expect(
      (await as(`/${draft.adapterId}/draft`, "PUT", { document })).status,
    ).toBe(403);
    expect(
      (
        await as(`/${draft.adapterId}/publish`, "POST", {
          draftId: draft.id,
          digest: draft.digest,
        })
      ).status,
    ).toBe(403);
  });
});
