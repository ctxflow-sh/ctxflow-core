import { and, asc, eq, sql } from "drizzle-orm";
import { conversation, turn } from "../db/schema";
import { inChain } from "../analytics/slice";
import type { LedgerContext } from "../ledger";
import type { TenantTx } from "../utils/tenant";
import type { TenantContext } from "../utils/require-permission";

/**
 * `/projects/:id/environments/:environmentId/(conversations|turns)/<numeric id>[/rest]`: the URL
 * of a conversation or a turn before refs. Ids are new after a replay, so only an id that still
 * exists can be redirected. Ids have at most 15 digits here (a safe integer). Also
 * `/turns/<trace id>[/rest]`, a bare 32-hex OTel trace id (what an engineer copies from a trace
 * viewer): it names the first turn of that trace.
 */
const LEGACY_ID =
  /^\/projects\/([^/]+)\/environments\/([^/]+)\/(conversations|turns)\/(\d{1,15}|[0-9a-fA-F]{32})(\/.*)?$/;
/** Length of a trace id in hex: tells it from a numeric row id (at most 15 digits). */
const TRACE_ID_LENGTH = 32;

/** The ref of a conversation or turn by its numeric id, or of the first turn of a trace id; null when none. */
async function refOf(
  tx: TenantTx,
  chain: LedgerContext,
  segment: string,
  key: string,
): Promise<string | null> {
  if (key.length === TRACE_ID_LENGTH) {
    const [first] = await tx
      .select({ ref: turn.ref })
      .from(turn)
      .where(and(...inChain(turn, chain), eq(turn.traceId, key.toLowerCase())))
      .orderBy(sql`${turn.startedAt} asc nulls last`, asc(turn.id))
      .limit(1);
    return first?.ref ?? null;
  }
  const id = Number(key);
  if (segment === "turns") {
    const [row] = await tx
      .select({ ref: turn.ref })
      .from(turn)
      .where(and(...inChain(turn, chain), eq(turn.id, id)));
    return row?.ref ?? null;
  }
  const [row] = await tx
    .select({ ref: conversation.ref })
    .from(conversation)
    .where(and(...inChain(conversation, chain), eq(conversation.id, id)));
  return row?.ref ?? null;
}

/**
 * Permanent redirect (301) from a numeric id URL to the URL with the stable ref, keeping the rest
 * of the path and the query string, so the address bar is corrected and the link keeps working
 * after the next replay. The id is looked up inside the caller's tenant (RLS), in the environment
 * of the URL: an id that does not exist there (or any environment of another tenant) is a 404.
 * A trace id answers 302 to the ref of the earliest turn of the trace (a later turn of the trace
 * can still arrive, so the target may change); a trace with no turn there is a 404 too.
 * Without a usable session the request passes untouched: the app sends the visitor to sign in.
 */
export default defineEventHandler(async (event) => {
  if (event.method !== "GET" && event.method !== "HEAD") return;
  const url = getRequestURL(event);
  const match = LEGACY_ID.exec(url.pathname);
  if (match === null) return;
  const [, projectId, environmentId, segment, key, rest] = match;
  if (
    projectId === undefined ||
    environmentId === undefined ||
    segment === undefined ||
    key === undefined
  ) {
    return;
  }
  const isTrace = key.length === TRACE_ID_LENGTH;
  // Conversations have no trace id URL.
  if (isTrace && segment === "conversations") return;
  let ctx: TenantContext;
  try {
    ctx = await requirePermission(event, { environment: ["read"] });
  } catch (error) {
    if (isError(error) && [401, 403, 409].includes(error.statusCode)) return;
    throw error;
  }
  let environment: string;
  let project: string;
  try {
    environment = decodeURIComponent(environmentId);
    project = decodeURIComponent(projectId);
  } catch {
    // A malformed percent escape names no environment.
    throw createError({ statusCode: 404, statusMessage: "Not found" });
  }
  const ref = await withEnvironment(ctx, environment, async (tx, chain) => {
    if (chain.projectId !== project) return null;
    return refOf(tx, chain, segment, key);
  });
  if (ref === null) {
    throw createError({
      statusCode: 404,
      statusMessage:
        segment === "turns" ? "Turn not found" : "Conversation not found",
    });
  }
  const base = `/projects/${projectId}/environments/${environmentId}`;
  return sendRedirect(
    event,
    `${base}/${segment}/${encodeURIComponent(ref)}${rest ?? ""}${url.search}`,
    isTrace ? 302 : 301,
  );
});
