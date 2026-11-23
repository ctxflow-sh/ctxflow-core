import { desc, eq } from "drizzle-orm";
import type { AdapterVersion } from "#shared/adapters";
import { toAdapterVersion } from "../../../../../../../control/adapters";
import {
  adapterRequest,
  requireAdapter,
} from "../../../../../../../control/store";
import { adapterVersion } from "../../../../../../../db/schema";

/** Versions of an adapter, newest first: the draft (if any) and every published version. */
export default defineEventHandler(async (event): Promise<AdapterVersion[]> => {
  const { ctx, scope, adapterId } = await adapterRequest(event, {
    adapter: ["read"],
  });
  const projectId = scope.projectId;
  const rows = await withTenant(
    ctx,
    async (tx) => {
      await requireAdapter(tx, scope, adapterId);
      return tx
        .select()
        .from(adapterVersion)
        .where(eq(adapterVersion.adapterId, adapterId))
        .orderBy(desc(adapterVersion.createdAt), desc(adapterVersion.id));
    },
    { projectId },
  );
  return rows.map(toAdapterVersion);
});
