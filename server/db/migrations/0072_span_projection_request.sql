-- Record detail: the request a write served. `span_projection` keeps the safe facts of an incoming request
-- on SERVER spans only (`server/trace/request.ts`): HTTP method, route template (else path without query or
-- fragment), status code, and the MCP method and `tools/call` tool. No URL with its query, no header.
-- Numbered 0072 so it does not collide with 0071 of another branch; `when` is above that one too.
ALTER TABLE "span_projection" ADD COLUMN "http_method" text;--> statement-breakpoint
ALTER TABLE "span_projection" ADD COLUMN "http_target" text;--> statement-breakpoint
ALTER TABLE "span_projection" ADD COLUMN "http_status_code" integer;--> statement-breakpoint
ALTER TABLE "span_projection" ADD COLUMN "mcp_method" text;--> statement-breakpoint
ALTER TABLE "span_projection" ADD COLUMN "mcp_tool" text;--> statement-breakpoint
-- Rows projected before this migration have no request facts: they are filled here from the span the ledger
-- stored (`evidence_event.payload -> 'span'`, the event at `span_projection.seq`), with the rules of
-- `requestOf` (`server/trace/request.ts`) and `safeTarget` (`shared/operation-access.ts`): SERVER spans only;
-- MCP method `mcp.method.name` (and for `tools/call` the tool `gen_ai.tool.name`, else the span name
-- `tools/call <tool>`); else HTTP method `http.request.method` / `http.method`, target `http.route` /
-- `url.path` / `http.target` (query, fragment and userinfo cut), status 100-599 from
-- `http.response.status_code` / `http.status_code`. First occurrence of a key wins, empty strings count as
-- absent. Difference from `safeTarget`: an absolute URL is not re-serialised by a URL parser (host case,
-- default port); real routes and paths are identical. One statement over the SERVER rows only, joined by the
-- unique key (chain, seq), so no batching is needed and no cursor reset: a row not projected yet is
-- projected later by `catchUp` with the new code. The migration runs as the table owner, which has no
-- `app.tenant_id`: `FORCE` is lifted on both tables for the update and set again before the guard.
CREATE FUNCTION pg_temp.span_attr(attrs jsonb, wanted text) RETURNS jsonb
LANGUAGE sql IMMUTABLE AS $$
  SELECT a -> 'value' FROM jsonb_array_elements(attrs) WITH ORDINALITY AS t(a, n)
  WHERE a ->> 'key' = wanted ORDER BY n LIMIT 1
$$;
--> statement-breakpoint
CREATE FUNCTION pg_temp.span_str(attrs jsonb, VARIADIC wanted text[]) RETURNS text
LANGUAGE sql IMMUTABLE AS $$
  SELECT v FROM unnest(wanted) WITH ORDINALITY AS k(key, n),
    LATERAL (SELECT nullif(pg_temp.span_attr(attrs, k.key) ->> 'stringValue', '') AS v) x
  WHERE v IS NOT NULL ORDER BY n LIMIT 1
$$;
--> statement-breakpoint
CREATE FUNCTION pg_temp.span_status(attrs jsonb, VARIADIC wanted text[]) RETURNS integer
LANGUAGE sql IMMUTABLE AS $$
  SELECT CASE WHEN c = trunc(c) AND c BETWEEN 100 AND 599 THEN c::integer END
  FROM (
    SELECT CASE
      WHEN v ? 'doubleValue' THEN (v ->> 'doubleValue')::numeric
      WHEN (v ->> 'intValue') ~ '^-?[0-9]{1,15}$' THEN (v ->> 'intValue')::numeric
    END AS c
    FROM unnest(wanted) WITH ORDINALITY AS k(key, n), LATERAL (SELECT pg_temp.span_attr(attrs, k.key) AS v) x
    WHERE v ? 'doubleValue' OR (v ->> 'intValue') ~ '^-?[0-9]{1,15}$'
    ORDER BY n LIMIT 1
  ) y
$$;
--> statement-breakpoint
-- `safeTarget`: trim, cut query and fragment, then cut userinfo from the authority (up to its last `@`).
CREATE FUNCTION pg_temp.safe_target(raw text) RETURNS text
LANGUAGE sql IMMUTABLE AS $$
  SELECT CASE
    WHEN t ~ '^[^/?#]*://' OR t LIKE '//%' THEN
      regexp_replace(t, '^((?:[^/?#]*:)?//)[^/]*@', '\1')
    ELSE t
  END
  FROM (SELECT regexp_replace(btrim(raw, E' \t\r\n'), '[?#].*$', '') AS t) q
$$;
--> statement-breakpoint
ALTER TABLE "span_projection" NO FORCE ROW LEVEL SECURITY;
--> statement-breakpoint
ALTER TABLE "evidence_event" NO FORCE ROW LEVEL SECURITY;
--> statement-breakpoint
WITH src AS (
  SELECT p.id, p.name, e.payload -> 'span' -> 'attributes' AS attrs
  FROM "span_projection" p
  JOIN "evidence_event" e
    ON e.tenant_id = p.tenant_id AND e.project_id = p.project_id AND e.environment_id = p.environment_id
   AND e.seq = p.seq AND e.kind = 'span'
  WHERE p.kind = 'server'
), facts AS (
  SELECT id, name, attrs,
         pg_temp.span_str(attrs, 'mcp.method.name') AS mcp_method,
         pg_temp.span_str(attrs, 'http.request.method', 'http.method') AS http_method
  FROM src
), calc AS (
  SELECT id,
         mcp_method,
         CASE WHEN mcp_method = 'tools/call' THEN coalesce(
           pg_temp.span_str(attrs, 'gen_ai.tool.name'),
           CASE WHEN name LIKE 'tools/call %' THEN nullif(btrim(substr(name, length('tools/call ') + 1)), '') END
         ) END AS mcp_tool,
         CASE WHEN mcp_method IS NULL THEN upper(http_method) END AS http_method,
         CASE WHEN mcp_method IS NULL AND http_method IS NOT NULL
           THEN nullif(pg_temp.safe_target(pg_temp.span_str(attrs, 'http.route', 'url.path', 'http.target')), '')
         END AS http_target,
         CASE WHEN mcp_method IS NULL AND http_method IS NOT NULL
           THEN pg_temp.span_status(attrs, 'http.response.status_code', 'http.status_code')
         END AS http_status_code
  FROM facts
)
UPDATE "span_projection" p SET
  "mcp_method" = c.mcp_method,
  "mcp_tool" = c.mcp_tool,
  "http_method" = left(c.http_method, 16),
  "http_target" = left(c.http_target, 1024),
  "http_status_code" = c.http_status_code
FROM calc c
WHERE p.id = c.id AND (c.mcp_method IS NOT NULL OR c.http_method IS NOT NULL);
--> statement-breakpoint
ALTER TABLE "evidence_event" FORCE ROW LEVEL SECURITY;
--> statement-breakpoint
ALTER TABLE "span_projection" FORCE ROW LEVEL SECURITY;
--> statement-breakpoint
DO $$
BEGIN
  IF (SELECT count(*) FROM pg_class WHERE oid IN ('public.span_projection'::regclass, 'public.evidence_event'::regclass)
        AND relrowsecurity AND relforcerowsecurity) <> 2 THEN
    RAISE EXCEPTION 'span_projection, evidence_event: row level security is not enabled and forced';
  END IF;
END
$$;
