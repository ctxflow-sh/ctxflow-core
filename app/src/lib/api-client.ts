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
export function operationKey(id: OperationId): QueryKey {
  return [{ _id: id }];
}
