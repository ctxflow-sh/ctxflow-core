import {
  CLOCK_SKEW_WARNING_SECONDS,
  activateRequestSchema,
  licenseGrantSchema,
  orgCertBodySchema,
  renewRequestSchema,
  type ActivateRequest,
  type LicenseCallFailure,
  type LicenseGrant,
  type RenewRequest,
} from "#shared/license";
import { log } from "../log";

/**
 * Longest a call to the license server may take. Below the request-scope budget of Workers (about 26 s
 * with its grace) so a slow server ends as `unreachable` instead of being cut off, and far below the
 * lease on those calls (2 minutes).
 */
const TIMEOUT_MS = 15_000;

/** Why a key, token or renewal call failed, from its HTTP status; null for a success status. */
function instanceFailure(status: number): InstanceFailure | null {
  if (status === 401) return "invalid_credential";
  if (status === 409) return "max_instances";
  if (status === 410) return "license_cancelled";
  return status >= 200 && status < 300 ? null : "unreachable";
}

/** Why a call for an org cert failed: 404 means the org has no license; 409 and 410 do not apply. */
function orgCertFailure(status: number): OrgCertFailure | null {
  if (status === 401) return "invalid_credential";
  if (status === 404) return "not_found";
  return status >= 200 && status < 300 ? null : "unreachable";
}

type InstanceFailure = Extract<
  LicenseCallFailure,
  | "invalid_credential"
  | "max_instances"
  | "license_cancelled"
  | "unreachable"
  | "bad_grant"
>;
type OrgCertFailure = Extract<
  LicenseCallFailure,
  "invalid_credential" | "not_found" | "unreachable" | "bad_grant"
>;

export type ServerCall =
  | {
      ok: true;
      grant: LicenseGrant;
      /** `server_time` minus the local clock, in seconds; null when the server did not send it. */
      skewSeconds: number | null;
    }
  | { ok: false; reason: InstanceFailure };

/** Base URL of the license server: `CTXFLOW_LICENSE_SERVER_URL`, read at run time (as on Workers), else the public one. */
function licenseServerUrl(): string {
  const url = process.env.CTXFLOW_LICENSE_SERVER_URL?.trim();
  const base = url || "https://license.ctxflow.sh";
  let end = base.length;
  while (end > 0 && base[end - 1] === "/") end--;
  return base.slice(0, end);
}

/** POSTs `body` (already cut to the closed field list of the contract) to the license server. */
async function post(path: string, body: unknown): Promise<ServerCall> {
  const base = licenseServerUrl();
  let res: Response;
  try {
    res = await fetch(`${base}${path}`, {
      method: "POST",
      headers: { "content-type": "application/json" },
      body: JSON.stringify(body),
      signal: AbortSignal.timeout(TIMEOUT_MS),
      redirect: "error",
    });
  } catch (error) {
    log.error("license.server_unreachable", { path }, error);
    return { ok: false, reason: "unreachable" };
  }
  const failure = instanceFailure(res.status);
  if (failure !== null) {
    if (failure === "unreachable") {
      log.warn("license.server_error", { path, status: res.status });
    }
    return { ok: false, reason: failure };
  }
  const parsed = licenseGrantSchema.safeParse(
    await res.json().catch(() => null),
  );
  if (!parsed.success) {
    log.warn("license.server_bad_response", { path });
    return { ok: false, reason: "bad_grant" };
  }
  const skewSeconds =
    parsed.data.server_time === undefined
      ? null
      : parsed.data.server_time - Math.floor(Date.now() / 1000);
  if (
    skewSeconds !== null &&
    Math.abs(skewSeconds) > CLOCK_SKEW_WARNING_SECONDS
  ) {
    log.warn("license.clock_skew", { path, skewSeconds });
  }
  return { ok: true, grant: parsed.data, skewSeconds };
}

/** `POST {base}/v1/activate`: a key or an activation token for this instance. */
export function requestActivate(request: ActivateRequest): Promise<ServerCall> {
  return post("/v1/activate", activateRequestSchema.parse(request));
}

/** `POST {base}/v1/renew`: the renewal token for a fresh cert and the next token. */
export function requestRenew(request: RenewRequest): Promise<ServerCall> {
  return post("/v1/renew", renewRequestSchema.parse(request));
}

export type OrgCertCall =
  { ok: true; cert: string } | { ok: false; reason: OrgCertFailure };

/** `GET {base}/v1/org-cert`: the current cert of one organization of this instance (raw JSON text). */
export async function requestOrgCert(
  instanceId: string,
  orgId: string,
): Promise<OrgCertCall> {
  const base = licenseServerUrl();
  const query = new URLSearchParams({ instance_id: instanceId, org_id: orgId });
  let res: Response;
  try {
    res = await fetch(`${base}/v1/org-cert?${query}`, {
      signal: AbortSignal.timeout(TIMEOUT_MS),
      redirect: "error",
    });
  } catch (error) {
    log.error("license.server_unreachable", { path: "/v1/org-cert" }, error);
    return { ok: false, reason: "unreachable" };
  }
  const failure = orgCertFailure(res.status);
  if (failure !== null) return { ok: false, reason: failure };
  const parsed = orgCertBodySchema.safeParse(
    await res.json().catch(() => null),
  );
  return parsed.success
    ? { ok: true, cert: parsed.data.cert }
    : { ok: false, reason: "bad_grant" };
}
