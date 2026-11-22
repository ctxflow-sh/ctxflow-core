import { omissionsQuerySchema, type OmissionPage } from "#shared/omissions";
import { listOmissions } from "../../../../analytics/omissions";

/**
 * Omissions of an environment, newest first (keyset on time, turn, kind, subject), filtered by
 * `kind`, `from` (inclusive), `to` (exclusive) and `agent`. Kinds whose signals are missing are
 * listed in `unavailable` and give no rows.
 */
export default defineEventHandler((event): Promise<OmissionPage> =>
  readEnvironmentSlice(event, omissionsQuerySchema, listOmissions),
);
