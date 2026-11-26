-- Key rotation (UX pass, phase 3, M9): `POST .../api-keys/:keyId/rotate` creates a new key and links
-- the old one to it. The old key keeps working until the user revokes it (no automatic revoke): the
-- Keys page shows it as "replaced, still in use". Revoking the new key while the old one is still
-- active unlinks the old one (the revoke endpoint clears it), so the old key is active again and can
-- be rotated once more; deleting the new key row unlinks it too (FK).
-- RLS and privileges are those of `api_key`.
ALTER TABLE "api_key" ADD COLUMN "replaced_by_id" text;--> statement-breakpoint
ALTER TABLE "api_key" ADD CONSTRAINT "api_key_replaced_by_id_api_key_id_fk" FOREIGN KEY ("replaced_by_id") REFERENCES "public"."api_key"("id") ON DELETE set null ON UPDATE no action;
--> statement-breakpoint
DO $$
BEGIN
  IF NOT has_column_privilege('ctxflow_app', 'public.api_key', 'replaced_by_id', 'SELECT')
     OR NOT has_column_privilege('ctxflow_app', 'public.api_key', 'replaced_by_id', 'UPDATE') THEN
    RAISE EXCEPTION 'api_key: ctxflow_app must be able to read and update replaced_by_id';
  END IF;
END
$$;
