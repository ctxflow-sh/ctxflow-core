import { environmentParamsSchema } from "#shared/agent-read";
import {
  provenanceQuerySchema,
  type ProvenanceGraph,
} from "#shared/provenance";
import { readProvenance } from "../../../analytics/provenance";

/**
 * The provenance graph of a context item (`start=item&turn&call&rank`), an artifact
 * (`start=artifact&kind&ref&version`) or a pipeline run (`start=run&run`), walked `backward` (where it
 * came from) or `forward` (what came of it) up to `depth` steps. At most 40 nodes; siblings above 6 are
 * groups that `expand` opens. Never content: ids, versions, declared names, counts and states.
 */
export default defineEventHandler(async (event): Promise<ProvenanceGraph> => {
  const ctx = await requirePermission(event, { environment: ["read"] });
  const { environmentId } = await getValidatedRouterParams(
    event,
    environmentParamsSchema.parse,
  );
  const query = await getValidatedQuery(event, provenanceQuerySchema.parse);
  return withEnvironment(
    ctx,
    environmentId,
    (tx, chain) => readProvenance(tx, chain, query),
    { snapshot: true },
  );
});
