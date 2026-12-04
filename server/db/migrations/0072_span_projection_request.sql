-- Record detail: the request a write served. `span_projection` keeps the safe facts of an incoming request
-- on SERVER spans only (`server/trace/request.ts`): HTTP method, route template (else path without query or
-- fragment), status code, and the MCP method and `tools/call` tool. No URL with its query, no header.
-- Numbered 0072 so it does not collide with 0071 of another branch; `when` is above that one too.
ALTER TABLE "span_projection" ADD COLUMN "http_method" text;--> statement-breakpoint
ALTER TABLE "span_projection" ADD COLUMN "http_target" text;--> statement-breakpoint
ALTER TABLE "span_projection" ADD COLUMN "http_status_code" integer;--> statement-breakpoint
ALTER TABLE "span_projection" ADD COLUMN "mcp_method" text;--> statement-breakpoint
ALTER TABLE "span_projection" ADD COLUMN "mcp_tool" text;--> statement-breakpoint
-- Rows projected before this migration have no request facts. Every cursor goes back to the start, so the
-- next trace read of a chain (`catchUp`) projects its ledger again and fills them; the rows stay in place
-- meanwhile (a projection of the same event overwrites its row). The migration runs as the table owner, which
-- has no `app.tenant_id`: `FORCE` is lifted for the update and set again before the guard.
ALTER TABLE "span_projection_cursor" NO FORCE ROW LEVEL SECURITY;
--> statement-breakpoint
UPDATE "span_projection_cursor" SET "last_seq" = 0, "attempted_at" = NULL, "updated_at" = now();
--> statement-breakpoint
ALTER TABLE "span_projection_cursor" FORCE ROW LEVEL SECURITY;
--> statement-breakpoint
DO $$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM pg_class WHERE oid = 'public.span_projection_cursor'::regclass AND relrowsecurity AND relforcerowsecurity) THEN
    RAISE EXCEPTION 'span_projection_cursor: row level security is not enabled and forced';
  END IF;
END
$$;
