import {
  validateAdapterResponseSchema,
  type ValidateAdapterResponse,
} from "#shared/adapters";
import {
  assertPublishable,
  configVersionOf,
  documentDigest,
} from "../../../../../../../control/adapters";
import {
  adapterRequest,
  readDraftBody,
  requireAdapter,
} from "../../../../../../../control/store";

/**
 * Checks a document the way a publish would (schema, regex pre-check, string `version`, fixed
 * `name` and `kind`) without signing and without saving anything. 200 `{ ok, digest, configVersion }`
 * or 422 with `data.errors`, the same shape as publish. Needs no signing key.
 */
export default defineEventHandler(
  async (event): Promise<ValidateAdapterResponse> => {
    const { ctx, scope, adapterId } = await adapterRequest(event, {
      adapter: ["update"],
    });
    const document = await readDraftBody(event);
    const current = await withTenant(
      ctx,
      (tx) => requireAdapter(tx, scope, adapterId),
      { projectId: scope.projectId },
    );
    const { version } = assertPublishable(document, current);
    const digest = documentDigest(document);
    return validateAdapterResponseSchema.parse({
      ok: true,
      digest,
      configVersion: configVersionOf(current.name, version, digest),
    });
  },
);
