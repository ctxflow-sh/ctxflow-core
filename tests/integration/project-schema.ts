/** The project as `GET /projects`, `POST /projects` and the rename return it, for tests that parse a response body. */
import { z } from "zod";
import { PROJECT_KINDS } from "../../shared/project-kind";

export const projectSchema = z.object({
  id: z.string().min(1),
  tenantId: z.string().min(1),
  name: z.string(),
  slug: z.string(),
  createdAt: z.iso.datetime(),
  kind: z.enum(PROJECT_KINDS),
  storeText: z.boolean(),
  textRetentionDays: z.number().int(),
  deletedAt: z.iso.datetime().nullable(),
});
