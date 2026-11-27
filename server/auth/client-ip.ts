/** Internal header that carries the client address to Better Auth (rate limiting, sessions). */
export const CLIENT_IP_HEADER = "x-ctxflow-client-ip";

declare module "h3" {
  interface H3EventContext {
    /** Client address resolved by `server/middleware/client-ip.ts`; shared with in-process fetches. */
    clientIp?: string;
    /** Nitro's per-runtime context; its entries are copied into the inner event of in-process fetches. */
    _platform?: Record<string, unknown>;
  }
}

/**
 * The client address: the first value of the header named in `CTXFLOW_TRUSTED_IP_HEADER` (set by
 * your reverse proxy or Cloudflare, which must replace client values), else the socket address.
 */
export function resolveClientIp(
  getHeader: (name: string) => string | undefined,
  socketAddress: string | undefined,
  env: NodeJS.ProcessEnv = process.env,
): string | undefined {
  const trusted = env.CTXFLOW_TRUSTED_IP_HEADER;
  const fromProxy = trusted
    ? getHeader(trusted)?.split(",")[0]?.trim()
    : undefined;
  return fromProxy || socketAddress;
}

/** Returns the request with `CLIENT_IP_HEADER` set to `address`, replacing any client value. */
export function withClientIp(
  request: Request,
  address: string | undefined,
): Request {
  const headers = new Headers(request.headers);
  headers.delete(CLIENT_IP_HEADER);
  if (address) headers.set(CLIENT_IP_HEADER, address);
  return new Request(request, { headers });
}
