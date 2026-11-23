import { adapterDraftBodySchema, type AdapterVersion } from "#shared/adapters";
import {
  nameAndKind,
  toAdapterVersion,
} from "../../../../../../../control/adapters";
import {
  adapterRequest,
  requireAdapter,
  saveDraft,
} from "../../../../../../../control/store";

/** Replaces the draft of an adapter, or starts a new one after a publish. Name and kind are fixed. */
export default defineEventHandler(async (event): Promise<AdapterVersion> => {
  const { ctx, scope, adapterId } = await adapterRequest(event, {
    adapter: ["update"],
  });
  const projectId = scope.projectId;
  const { document } = await readValidatedBody(
    event,
    adapterDraftBodySchema.parse,
  );
  return withTenant(
    ctx,
    async (tx) => {
      const current = await requireAdapter(tx, scope, adapterId);
      const id = nameAndKind(document);
      if (id?.name !== current.name || id.kind !== current.kind) {
        throw createError({
          statusCode: 422,
          statusMessage: `The document must keep name "${current.name}" and kind "${current.kind}"`,
        });
      }
      return toAdapterVersion(
        await saveDraft(tx, scope, adapterId, document, ctx.userId),
      );
    },
    { projectId },
  );
});
