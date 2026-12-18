import type { QueryKey } from "@tanstack/vue-query";
import { client } from "@/generated/api/client.gen";
import type * as operations from "@/generated/api/sdk.gen";
import { apiErrorOf } from "@/lib/errors";

// A response that is not 2xx throws an `ApiError` (the envelope as the server sent it). A failure
// without a response (network, abort) passes through as it is.
client.interceptors.error.use((error, response) =>
  response !== undefined && !response.ok
    ? apiErrorOf(error, response.status)
    : error,
);

/** The id of an operation of the API: the name of its function in the generated client. */
export type OperationId = keyof typeof operations;

/** A partial query key: it matches the queries of the operation whatever their parameters. */
/** Whether a query key is a read of this environment (a generated query with its id in the path). */
export function isEnvironmentRead(
  key: QueryKey,
  environmentId: string,
): boolean {
  const head: unknown = key[0];
  if (typeof head !== "object" || head === null || !("path" in head))
    return false;
  const path: unknown = head.path;
  return (
    typeof path === "object" &&
    path !== null &&
    "environmentId" in path &&
    path.environmentId === environmentId
  );
}

/** The query key prefix of the generated queries of an operation (to invalidate them all). */
export function operationKey(id: OperationId): QueryKey {
  return [{ _id: id }];
}
