/**
 * Demo agent protocol, version 1.
 *
 * The demo agent is an external service. The core and the service talk through this protocol,
 * and the core owns it:
 * - the service API (`demoProtocolContract`), which the service implements and the core calls
 *   with `Authorization: Bearer <shared secret>`;
 * - the embed token (`./token.ts`) that the core signs for the iframe and the service verifies;
 * - the `postMessage` messages between the iframe and the host page.
 *
 * The service keeps a pinned copy of this folder and its CI diffs it against the core, so these
 * files are self-contained: they import only `zod` and `@orpc/contract`, and use only WebCrypto
 * (they run on Node and on Cloudflare Workers).
 */
import { oc } from "@orpc/contract";
import { z } from "zod";

export {
  EMBED_TOKEN_MAX_SECONDS,
  EmbedTokenError,
  embedClaimsSchema,
  signEmbedToken,
  verifyEmbedToken,
} from "./token";
export type { EmbedClaims, EmbedTokenErrorReason } from "./token";

/** Version of the protocol. */
export const DEMO_PROTOCOL = 1;

/** The service asks for a new read key when the one it holds expires within this many days. */
export const READ_KEY_RENEW_DAYS = 7;

/** Service health; `chat` is true when the service has its AI keys. */
export const healthSchema = z.object({
  protocol: z.literal(DEMO_PROTOCOL),
  chat: z.boolean(),
});

/**
 * What lets the service read a project through the MCP server of the core: a service key with the
 * role `viewer`, limited to that project, that expires (`ctxs_` prefix, the core's service key).
 */
export const readAccessSchema = z.object({
  key: z.string().regex(/^ctxs_[A-Za-z0-9_-]{16,256}$/),
  /** Expiry of the key as an ISO-8601 timestamp (UTC). */
  expiresAt: z.iso.datetime(),
});

/** What the core sends to register a project: where and with which key the service sends its traces. */
export const projectRegistrationSchema = z.object({
  /** Tenant id: a Better Auth organization id (a random string, not a UUID). */
  tenantId: z.string().min(1).max(128),
  environmentId: z.uuid(),
  /**
   * Same shape as `SECRET_RE` in `server/api-keys/api-keys.rules.ts`; keep both in step. Sent only
   * when the service needs it (`needsKey`); the service keeps the one it has otherwise.
   */
  ingestKey: z
    .string()
    .regex(/^ctx_[0-9a-f]{8}_[A-Za-z0-9_-]{43}$/)
    .optional(),
  otlpEndpoint: z.url(),
  /** A read key and where to use it. Sent only when the service needs one (`needsReadKey`). */
  readAccess: readAccessSchema.optional(),
});

/** Registration state of a project in the service. */
export const projectStateSchema = z.object({
  registered: z.boolean(),
  /** The service has no ingest key for the project. */
  needsKey: z.boolean(),
  /** The service has no read key for the project, or it expires within `READ_KEY_RENEW_DAYS`. */
  needsReadKey: z.boolean().default(false),
});

/** Messages from the iframe to the host page. */
export const frameMessageSchema = z.discriminatedUnion("type", [
  z.object({ type: z.literal("ctxflow-demo/ready"), v: z.literal(1) }),
  z.object({
    type: z.literal("ctxflow-demo/turn-started"),
    traceId: z.string().regex(/^[0-9a-f]{32}$/),
    conversationId: z.string().min(1).max(256),
  }),
  z.object({
    type: z.literal("ctxflow-demo/turn-ended"),
    traceId: z.string().regex(/^[0-9a-f]{32}$/),
  }),
  z.object({
    type: z.literal("ctxflow-demo/pipeline-started"),
    runRef: z.string().min(1).max(256),
  }),
  z.object({ type: z.literal("ctxflow-demo/token-request") }),
  /** Whether the agent can read the project's data through the MCP now; sent when it is known and when it changes. */
  z.object({
    type: z.literal("ctxflow-demo/status"),
    projectData: z.boolean(),
  }),
  /** The visitor picked the trace of an answer: the host opens that entry of its Trace Explorer. */
  z.object({
    type: z.literal("ctxflow-demo/focus-trace"),
    traceId: z.string().regex(/^[0-9a-f]{32}$/),
  }),
]);

/** Messages from the host page to the iframe. */
export const hostMessageSchema = z.discriminatedUnion("type", [
  z.object({
    type: z.literal("ctxflow-demo/token"),
    token: z.string().min(1).max(4096),
    /** Expiry of the token as an ISO-8601 timestamp (UTC), for example `2026-12-15T10:15:00.000Z`. */
    expiresAt: z.iso.datetime(),
  }),
  z.object({
    type: z.literal("ctxflow-demo/theme"),
    theme: z.enum(["dark", "light"]),
  }),
]);

export type Health = z.infer<typeof healthSchema>;
export type ReadAccess = z.infer<typeof readAccessSchema>;
export type ProjectRegistration = z.infer<typeof projectRegistrationSchema>;
export type ProjectState = z.infer<typeof projectStateSchema>;
export type FrameMessage = z.infer<typeof frameMessageSchema>;
export type HostMessage = z.infer<typeof hostMessageSchema>;

/** The endpoints the service implements. */
export const demoProtocolContract = {
  health: oc.route({ method: "GET", path: "/v1/health" }).output(healthSchema),
  project: oc
    .route({ method: "GET", path: "/v1/projects/{projectId}" })
    .input(z.object({ projectId: z.uuid() }))
    .output(projectStateSchema),
  register: oc
    .route({ method: "PUT", path: "/v1/projects/{projectId}" })
    .input(projectRegistrationSchema.extend({ projectId: z.uuid() }))
    .output(projectStateSchema),
};
