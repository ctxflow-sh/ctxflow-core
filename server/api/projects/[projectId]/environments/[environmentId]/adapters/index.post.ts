import type { AdapterVersion } from "#shared/adapters";
import {
  documentDigest,
  identityErrors,
  nameAndKind,
  toAdapterVersion,
} from "../../../../../../control/adapters";
import {
  readDraftBody,
  requireEnvironment,
} from "../../../../../../control/store";
import { adapter, adapterVersion } from "../../../../../../db/schema";

/** Creates an adapter (name and kind come from the document) with its first draft. */
export default defineEventHandler(async (event): Promise<AdapterVersion> => {
  const ctx = await requirePermission(event, { adapter: ["create"] });
  const projectId = getRouterParam(event, "projectId") ?? "";
  const environmentId = getRouterParam(event, "environmentId") ?? "";
  const document = await readDraftBody(event);
  const id = nameAndKind(document);
  if (id === null) {
    throw createError({
      statusCode: 422,
      statusMessage: "The document needs string `name` and `kind`",
    });
  }
  const errors = identityErrors(id.name, id.kind);
  if (errors.length > 0) {
    throw createError({
      statusCode: 422,
      statusMessage: "Invalid adapter identity",
      data: { errors },
    });
  }
  const scope = { tenantId: ctx.tenantId, projectId, environmentId };
  try {
    return await withTenant(
      ctx,
      async (tx) => {
        await requireEnvironment(tx, scope);
        const adapterId = crypto.randomUUID();
        await tx.insert(adapter).values({
          id: adapterId,
          ...scope,
          name: id.name,
          kind: id.kind,
          createdBy: ctx.userId,
        });
        const [draft] = await tx
          .insert(adapterVersion)
          .values({
            id: crypto.randomUUID(),
            ...scope,
            adapterId,
            status: "draft",
            document,
            digest: documentDigest(document),
            createdBy: ctx.userId,
          })
          .returning();
        if (!draft) throw new Error("adapter_version insert returned no row");
        return toAdapterVersion(draft);
      },
      { projectId },
    );
  } catch (error) {
    if (isUniqueViolation(error)) {
      throw createError({
        statusCode: 409,
        statusMessage: "An adapter with this name already exists",
      });
    }
    throw error;
  }
});
