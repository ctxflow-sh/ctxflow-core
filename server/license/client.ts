import {
  CLOCK_SKEW_WARNING_SECONDS,
  activateRequestSchema,
  licenseGrantSchema,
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

export type ServerCall =
  | {
      ok: true;
      grant: LicenseGrant;
      /** `server_time` minus the local clock, in seconds; null when the server did not send it. */
      skewSeconds: number | null;
    }
  | {
      ok: false;
      reason: Extract<
        LicenseCallFailure,
        | "invalid_credential"
        | "max_instances"
        | "license_cancelled"
        | "unreachable"
        | "bad_grant"
      >;
    };

/** POSTs `body` (already cut to the closed field list of the contract) to the license server. */
async function post(path: string, body: unknown): Promise<ServerCall> {
  const base = useRuntimeConfig().licenseServerUrl.replace(/\/+$/, "");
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
  if (res.status === 401) return { ok: false, reason: "invalid_credential" };
  if (res.status === 409) return { ok: false, reason: "max_instances" };
  if (res.status === 410) return { ok: false, reason: "license_cancelled" };
  if (!res.ok) {
    log.warn("license.server_error", { path, status: res.status });
    return { ok: false, reason: "unreachable" };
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
