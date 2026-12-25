-- name: InsertInstance :exec
-- Creates the instance row if it does not exist, so every replica reads the same id.
INSERT INTO licensing.instance (id) VALUES (@id) ON CONFLICT DO NOTHING;

-- name: RaiseMaxSeenNow :one
-- Raises the clock reading to now, never lowers it, and returns the row with the time of the database.
UPDATE licensing.instance AS i
SET max_seen_now = greatest(max_seen_now, @now::bigint)
WHERE singleton = true
RETURNING sqlc.embed(i), now()::timestamptz AS database_now;

-- name: GetInstance :one
SELECT sqlc.embed(i), now()::timestamptz AS database_now FROM licensing.instance AS i;

-- name: GetInstanceLicense :one
SELECT * FROM licensing.instance_license;

-- name: MarkAttempt :exec
-- Records a failed call: the background sync waits an hour from now before it tries again.
UPDATE licensing.instance SET last_attempt_at = now() WHERE singleton = true;

-- name: AcquireLease :one
-- Takes the lease on the hub calls for 2 minutes; no row when another node holds it.
UPDATE licensing.instance
SET lock_until = now() + interval '2 minutes', lock_owner = @owner::text
WHERE singleton = true AND (lock_until IS NULL OR lock_until < now())
RETURNING id;

-- name: ReleaseLease :exec
UPDATE licensing.instance
SET lock_until = NULL, lock_owner = NULL
WHERE singleton = true AND lock_owner = @owner::text;

-- name: HoldLease :execrows
-- Checks, in the writing transaction, that the lease is still held; it also clears the retry gate and records the skew.
UPDATE licensing.instance
SET last_attempt_at = NULL, clock_skew_seconds = coalesce(sqlc.narg('skew_seconds')::int, clock_skew_seconds)
WHERE singleton = true AND lock_owner = @owner::text AND lock_until > now();

-- name: RaiseIat :execrows
-- Raises the high-water iat of a license; no row when iat is older than the one already seen.
INSERT INTO licensing.license_iat_seen (license_id, max_iat)
VALUES (@license_id, @iat::bigint)
ON CONFLICT (license_id) DO UPDATE SET max_iat = @iat::bigint
WHERE licensing.license_iat_seen.max_iat <= @iat::bigint;

-- name: StorePastedCert :exec
-- Stores a pasted cert. A renewal token belongs to one license: it stays only for the same license.
INSERT INTO licensing.instance_license (cert_raw, license_id, iat)
VALUES (@cert_raw, @license_id, @iat::bigint)
ON CONFLICT (singleton) DO UPDATE SET
  cert_raw = @cert_raw,
  license_id = @license_id,
  iat = @iat::bigint,
  renewal_token = CASE WHEN licensing.instance_license.license_id = @license_id THEN licensing.instance_license.renewal_token ELSE NULL END,
  last_renewed_at = CASE WHEN licensing.instance_license.license_id = @license_id THEN licensing.instance_license.last_renewed_at ELSE NULL END,
  updated_at = now();

-- name: StoreGrantedCert :exec
-- Stores a cert from the hub with its renewal token; the renewal clock restarts.
INSERT INTO licensing.instance_license (cert_raw, license_id, iat, renewal_token, last_renewed_at)
VALUES (@cert_raw, @license_id, @iat::bigint, @renewal_token, now())
ON CONFLICT (singleton) DO UPDATE SET
  cert_raw = @cert_raw,
  license_id = @license_id,
  iat = @iat::bigint,
  renewal_token = @renewal_token,
  last_renewed_at = now(),
  updated_at = now();

-- name: OrganizationExists :one
SELECT EXISTS (SELECT 1 FROM organization WHERE id = @id) AS known;

-- name: GetOrgCert :one
-- The stored cert text of an organization.
SELECT cert_raw FROM licensing.org_license WHERE org_id = @org_id;

-- name: UpsertOrgCert :execrows
-- Stores the org cert unless the org holds a newer one (never older than what it holds, whatever license it came from).
INSERT INTO licensing.org_license (org_id, cert_raw, license_id, iat)
VALUES (@org_id, @cert_raw, @license_id, @iat::bigint)
ON CONFLICT (org_id) DO UPDATE SET
  cert_raw = @cert_raw,
  license_id = @license_id,
  iat = @iat::bigint,
  updated_at = now()
WHERE licensing.org_license.iat <= @iat::bigint;
