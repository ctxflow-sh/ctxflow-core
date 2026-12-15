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

/** Service health; `chat` is true when the service has its AI keys. */
export const healthSchema = z.object({
  protocol: z.literal(DEMO_PROTOCOL),
  chat: z.boolean(),
});

/** What the core sends to register a project: where and with which key the service sends its traces. */
export const projectRegistrationSchema = z.object({
  tenantId: z.uuid(),
  environmentId: z.uuid(),
  ingestKey: z.string().regex(/^ctx_[0-9a-f]{8}_[A-Za-z0-9_-]{43}$/),
  otlpEndpoint: z.url(),
});

/** Registration state of a project in the service. */
export const projectStateSchema = z.object({
  registered: z.boolean(),
  needsKey: z.boolean(),
});

/** Messages from the iframe to the host page. */
export const frameMessageSchema = z.discriminatedUnion("type", [
  z.object({ type: z.literal("ctxflow-demo/ready"), v: z.literal(1) }),
  z.object({
    type: z.literal("ctxflow-demo/turn-started"),
    traceId: z.string(),
    conversationId: z.string(),
  }),
  z.object({ type: z.literal("ctxflow-demo/turn-ended"), traceId: z.string() }),
  z.object({
    type: z.literal("ctxflow-demo/pipeline-started"),
    runRef: z.string(),
  }),
  z.object({ type: z.literal("ctxflow-demo/token-request") }),
]);

/** Messages from the host page to the iframe. */
export const hostMessageSchema = z.discriminatedUnion("type", [
  z.object({
    type: z.literal("ctxflow-demo/token"),
    token: z.string(),
    expiresAt: z.number().int(),
  }),
  z.object({
    type: z.literal("ctxflow-demo/theme"),
    theme: z.enum(["dark", "light"]),
  }),
]);

export type Health = z.infer<typeof healthSchema>;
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
