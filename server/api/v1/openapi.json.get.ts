import { defineEventHandler } from "h3";
import { contract } from "#shared/contract";
import {
  generateOpenApi,
  type OpenApiDocument,
} from "../../orpc/infra/openapi";

/** Build-time constant (see `replace` in `nitro.config.ts`): the version of this build. */
declare const __CTXFLOW_VERSION__: string;

let publicSpec: Promise<OpenApiDocument> | undefined;

/**
 * The public OpenAPI document (procedures `done` with `meta.audience` `public`), generated from the
 * contract at runtime so it also works on Workers, which have no filesystem. It is built once per
 * process: the contract does not change while the server runs.
 */
export default defineEventHandler(() => {
  publicSpec ??= generateOpenApi(contract, "public", __CTXFLOW_VERSION__);
  return publicSpec;
});
