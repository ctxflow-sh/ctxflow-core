/**
 * Conventions every domain contract follows: the procedure builder with its metadata, the shapes
 * that are the same in every endpoint (ISO 8601 times, ids, cursor pages) and the way a route is
 * declared. A domain file imports from here and never redefines them.
 */
import { oc } from "@orpc/contract";
import type { HTTPMethod, HTTPPath } from "@orpc/contract";
import { z } from "zod";

/**
 * Metadata of a procedure, read by the OpenAPI script and by the output validation of the server.
 * - `status`: `planned` until the procedure is released; only `done` ones can reach the public spec.
 * - `audience`: who the procedure is for. Only `public` ones reach the public spec (together with
 *   `status: "done"`); `internal` ones (the web UI's own, such as organization or licence
 *   management) are only in the internal spec. Every procedure declares it; there is no default.
 * - `scope`: what a `public` procedure acts on; every public procedure declares it. `organization`
 *   is the organization as a whole (creating a project, organization usage): a credential limited
 *   to one project is refused there with 403. `project` is one project or one of its environments
 *   (its input names it). `instance` needs no organization (health).
 * - `mcp`: whether the MCP server exposes the procedure as a tool (the server is generated from the
 *   contract: tool name from `operationId`, description from `summary` and `description`, input from
 *   `.input()`, read-only hint from GET). A `public` procedure declares it explicitly, with
 *   `expose: true` or `false`; an `internal` one never does. `description` is extra text for the model
 *   when the human `summary` is not enough to pick the tool (for example which tool gives the ids).
 * - `largeRead`: the response is big (long lists, exports): its output is validated in dev and
 *   test builds, but not in production, where validation costs as much as the read itself.
 */
export interface ProcedureMeta {
  status: "planned" | "done";
  audience?: "public" | "internal";
  scope?: "organization" | "project" | "instance";
  mcp?: { expose: boolean; description?: string };
  largeRead?: boolean;
}

/** The contract builder: every procedure starts `planned`, so a new one never leaks into the public spec (and `check:contract` makes it declare its `audience`). */
export const api = oc.$meta<ProcedureMeta>({ status: "planned" });

/** What the contract needs to say about a route; every field is mandatory so none is forgotten. */
export interface RouteDefinition {
  method: Exclude<HTTPMethod, "HEAD">;
  /** Path under `/api/v1`. `{name}` marks a path parameter. */
  path: HTTPPath;
  /** Unique, stable name of the operation (`camelCase`); it names the client method in the spec. */
  operationId: string;
  /** Groups of the OpenAPI document; at least one. */
  tags: readonly [string, ...string[]];
  summary: string;
  description?: string;
  /** HTTP status of a successful response; 200 when omitted. */
  successStatus?: number;
}

/** Starts a procedure with its route. Chain `.input()`, `.output()`, `.errors()` and `.meta()` after it. */
export function route(definition: RouteDefinition) {
  return api.route({
    ...definition,
    tags: [...definition.tags],
  });
}

/** An ISO 8601 date-time string (UTC, `Z`); the one format of every time on the wire. */
export const isoDateTime = z.iso.datetime();

/** An ISO 8601 date-time string that may carry an offset (`+02:00`), for times a client sends. */
export const isoDateTimeOffset = z.iso.datetime({ offset: true });

/** Id of a row of ours (organization, project, environment, key): an opaque non-empty string. */
export const idSchema = z.string().min(1);

/** Path parameters of a project route. */
export const projectParams = z.object({ projectId: idSchema });

/** Path parameters of an environment route. */
export const environmentParams = z.object({ environmentId: idSchema });

/** Largest page a list endpoint returns. */
export const MAX_PAGE_SIZE = 100;

/** Input of a paged list: an opaque `cursor` from the previous page's `nextCursor`, and the page size. */
export const pageInput = z.object({
  cursor: z.string().min(1).max(2000).optional(),
  limit: z.number().int().min(1).max(MAX_PAGE_SIZE).default(50),
});

/** Output of a paged list; `nextCursor` is null on the last page. */
export function pageOutput<T extends z.ZodType>(item: T) {
  return z.object({
    items: z.array(item),
    nextCursor: z.string().min(1).nullable(),
  });
}

/** Input of a procedure that takes none: a client may omit it, and a request that carries extras is still accepted. */
export const noInput = z.object({}).optional();
