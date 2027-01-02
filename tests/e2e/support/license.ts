import type postgres from "postgres";
import { E2E_ENV } from "../global-setup.ts";

/** POSTs to the control API of the license stub that the built server talks to. */
export async function control(path: string, body: unknown): Promise<unknown> {
  const base = process.env[E2E_ENV.licenseStubUrl];
  if (base === undefined) throw new Error("the license stub is not running");
  const res = await fetch(`${base}${path}`, {
    method: "POST",
    body: JSON.stringify(body),
  });
  if (!res.ok) throw new Error(`stub ${path} -> ${res.status}`);
  return res.json();
}

let keySeq = 0;
/** A license of the stub with `features`, under a key of its own. */
export async function newLicense(features: string[]): Promise<string> {
  const key = `e2e-key-${process.pid}-${++keySeq}`;
  await control("/control/license", { key, plan: "plan_a", features });
  return key;
}

/** Leaves the instance without a license (the database is shared by the whole run). */
export async function removeLicense(admin: postgres.Sql): Promise<void> {
  await admin`delete from licensing.instance_license`;
  await admin`delete from licensing.license_iat_seen`;
  await admin`update licensing.instance set max_seen_now = 0, lock_until = null, lock_owner = null,
    last_attempt_at = null, clock_skew_seconds = null`;
}
