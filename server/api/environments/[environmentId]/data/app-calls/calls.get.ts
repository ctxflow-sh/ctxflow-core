import {
  appCallRowsQuerySchema,
  type AppCallRowsPage,
} from "#shared/data-views";
import { listAppCallRows } from "../../../../../analytics/app-calls";

/**
 * The calls of one app-call group (service, protocol, host, template: an absent key is null),
 * newest first, paginated with a cursor. `from` and `to` are required.
 */
export default defineEventHandler((event): Promise<AppCallRowsPage> =>
  readEnvironmentSlice(event, appCallRowsQuerySchema, listAppCallRows),
);
