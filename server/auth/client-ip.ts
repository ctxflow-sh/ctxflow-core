import { runtimeEnv } from "../utils/cloudflare-env";

/** Internal header that carries the client address to Better Auth (rate limiting, sessions). */
export const CLIENT_IP_HEADER = "x-ctxflow-client-ip";

/**
 * Returns the request with `CLIENT_IP_HEADER` set by the server, replacing any client value.
 * The address is the first value of the header named in `CTXFLOW_TRUSTED_IP_HEADER` (set by
 * your reverse proxy, which must replace client values), else the socket address.
 */
export function withClientIp(
  request: Request,
  socketAddress: string | undefined,
  env: NodeJS.ProcessEnv = runtimeEnv(),
): Request {
  const trusted = env.CTXFLOW_TRUSTED_IP_HEADER;
  const fromProxy = trusted
    ? request.headers.get(trusted)?.split(",")[0]?.trim()
    : undefined;
  const headers = new Headers(request.headers);
  headers.delete(CLIENT_IP_HEADER);
  const address = fromProxy || socketAddress;
  if (address) headers.set(CLIENT_IP_HEADER, address);
  return new Request(request, { headers });
}
