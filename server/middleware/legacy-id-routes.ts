import { and, eq } from "drizzle-orm";
import { conversation, turn } from "../db/schema";
import { inChain } from "../analytics/slice";
import type { TenantContext } from "../utils/require-permission";

/**
 * `/projects/:id/environments/:environmentId/(conversations|turns)/<numeric id>[/rest]`: the URL
 * of a conversation or a turn before refs. Ids are new after a replay, so only an id that still
 * exists can be redirected. Ids have at most 15 digits here (a safe integer).
 */
const LEGACY_ID =
  /^\/projects\/([^/]+)\/environments\/([^/]+)\/(conversations|turns)\/(\d{1,15})(\/.*)?$/;

/**
 * Permanent redirect (301) from a numeric id URL to the URL with the stable ref, keeping the rest
 * of the path and the query string, so the address bar is corrected and the link keeps working
 * after the next replay. The id is looked up inside the caller's tenant (RLS), in the environment
 * of the URL: an id that does not exist there (or any environment of another tenant) is a 404.
 * Without a usable session the request passes untouched: the app sends the visitor to sign in.
 */
export default defineEventHandler(async (event) => {
  if (event.method !== "GET" && event.method !== "HEAD") return;
  const url = getRequestURL(event);
  const match = LEGACY_ID.exec(url.pathname);
  if (match === null) return;
  const [, projectId, environmentId, segment, digits, rest] = match;
  if (
    projectId === undefined ||
    environmentId === undefined ||
    digits === undefined
  ) {
    return;
  }
  let ctx: TenantContext;
  try {
    ctx = await requirePermission(event, { environment: ["read"] });
  } catch (error) {
    if (isError(error) && [401, 403, 409].includes(error.statusCode)) return;
    throw error;
  }
  const id = Number(digits);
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
    const [row] =
      segment === "turns"
        ? await tx
            .select({ ref: turn.ref })
            .from(turn)
            .where(and(...inChain(turn, chain), eq(turn.id, id)))
        : await tx
            .select({ ref: conversation.ref })
            .from(conversation)
            .where(
              and(...inChain(conversation, chain), eq(conversation.id, id)),
            );
    return row?.ref ?? null;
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
    301,
  );
});
