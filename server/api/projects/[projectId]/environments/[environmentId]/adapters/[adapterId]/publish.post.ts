import { eq, sql } from "drizzle-orm";
import {
  publishAdapterBodySchema,
  type UnavailableReason,
  type AdapterVersion,
} from "#shared/adapters";
import {
  ADAPTER_SCHEMA_ID,
  documentDigest,
  assertPublishable,
  guardSchema,
  documentOf,
  signDocument,
  toAdapterVersion,
  type SignedDocument,
} from "../../../../../../../control/adapters";
import { SigningKeyError } from "../../../../../../../control/signing";
import {
  adapterRequest,
  lockDraft,
  requireAdapter,
} from "../../../../../../../control/store";
import { adapterVersion } from "../../../../../../../db/schema";
import { log } from "../../../../../../../log";

/**
 * Publishes the draft the caller reviewed (`{ draftId, digest }`: its id and the JCS digest of its content): validates it against the adapter schema,
 * canonicalizes (JCS), signs with the deployment key and freezes the row. 422 with the schema
 * errors for an invalid document, 409 without a draft, when the open draft has another id or digest or
 * when this exact version was already published, 503 without a signing key.
 */
export default defineEventHandler(async (event): Promise<AdapterVersion> => {
  const { ctx, scope, adapterId } = await adapterRequest(event, {
    adapter: ["publish"],
  });
  const projectId = scope.projectId;
  const { draftId, digest } = await readValidatedBody(
    event,
    publishAdapterBodySchema.parse,
  );
  try {
    return await withTenant(
      ctx,
      async (tx) => {
        const current = await requireAdapter(tx, scope, adapterId);
        const draft = await lockDraft(tx, adapterId);
        if (!draft) {
          throw createError({
            statusCode: 409,
            statusMessage: "The adapter has no draft to publish",
          });
        }
        const document = documentOf(draft.document);
        if (draft.id !== draftId || documentDigest(document) !== digest) {
          throw createError({
            statusCode: 409,
            statusMessage:
              "The open draft is not the one reviewed: its id or content changed",
          });
        }
        const { version } = assertPublishable(document, current);
        const signed = guardSchema(() =>
          signOrFail(document, current.name, version),
        );
        const [published] = await tx
          .update(adapterVersion)
          .set({
            status: "published",
            digest: signed.digest,
            configVersion: signed.configVersion,
            signature: signed.signature,
            keyId: signed.keyId,
            schemaId: ADAPTER_SCHEMA_ID,
            publishedAt: sql`now()`,
          })
          .where(eq(adapterVersion.id, draft.id))
          .returning();
        if (!published)
          throw new Error("adapter_version update returned no row");
        return toAdapterVersion(published);
      },
      { projectId },
    );
  } catch (error) {
    if (isUniqueViolation(error)) {
      throw createError({
        statusCode: 409,
        statusMessage: "This adapter version is already published",
      });
    }
    throw error;
  }
});

/** Signs, mapping a missing or invalid deployment key to 503 (an operator error). */
function signOrFail(
  document: ReturnType<typeof documentOf>,
  name: string,
  version: string,
): SignedDocument {
  try {
    return signDocument(document, name, version);
  } catch (error) {
    if (error instanceof SigningKeyError) {
      log.error(`adapters: ${error.message}`);
      throw createError({
        statusCode: 503,
        statusMessage: "Adapter signing key is not configured",
        data: { reason: "no-key" satisfies UnavailableReason },
      });
    }
    throw error;
  }
}
