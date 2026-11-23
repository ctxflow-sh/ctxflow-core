import { eq } from "drizzle-orm";
import type { AdapterVersion } from "#shared/adapters";
import {
  adapterDocumentErrors,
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

/**
 * Publishes the draft: validates it against the adapter schema, canonicalizes (JCS), signs with
 * the deployment key and freezes the row. 422 with the schema errors for an invalid document,
 * 409 without a draft or when this exact version was already published, 503 without a signing key.
 */
export default defineEventHandler(async (event): Promise<AdapterVersion> => {
  const { ctx, scope, adapterId } = await adapterRequest(event, {
    adapter: ["publish"],
  });
  const projectId = scope.projectId;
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
        const errors = adapterDocumentErrors(document);
        const version = document.version;
        if (
          errors.length > 0 ||
          typeof version !== "string" ||
          document.name !== current.name
        ) {
          throw createError({
            statusCode: 422,
            statusMessage: "Invalid adapter document",
            data: { errors },
          });
        }
        const signed = signOrFail(document, current.name, version);
        const [published] = await tx
          .update(adapterVersion)
          .set({
            status: "published",
            digest: signed.digest,
            configVersion: signed.configVersion,
            signature: signed.signature,
            keyId: signed.keyId,
            publishedAt: new Date(),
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
      console.error(`adapters: ${error.message}`);
      throw createError({
        statusCode: 503,
        statusMessage: "Adapter signing key is not configured",
      });
    }
    throw error;
  }
}
