import handler from "nitropack/presets/cloudflare/runtime/cloudflare-module";

/**
 * Largest request body any route accepts: the OTLP wire body (5 MiB, `MAX_BODY_BYTES` in
 * `server/routes/v1/traces.post.ts`) plus margin. Every other route takes small JSON.
 */
const MAX_REQUEST_BYTES = 5 * 1024 * 1024 + 64 * 1024;

const tooLarge = () =>
  new Response(JSON.stringify({ message: "request body too large" }), {
    status: 413,
    headers: { "content-type": "application/json" },
  });

/** Request with its body capped, or the 413 to send; the body is not read here. */
function capBody(request: Request): {
  request: Request;
  exceeded: () => boolean;
} {
  let exceeded = false;
  const declared = Number(request.headers.get("content-length"));
  if (request.body === null || (Number.isFinite(declared) && declared > 0)) {
    exceeded = declared > MAX_REQUEST_BYTES;
    return { request, exceeded: () => exceeded };
  }
  let seen = 0;
  const counter = new TransformStream<Uint8Array, Uint8Array>({
    transform(chunk, controller) {
      seen += chunk.byteLength;
      if (seen > MAX_REQUEST_BYTES) {
        exceeded = true;
        controller.error(new Error("request body too large"));
      } else controller.enqueue(chunk);
    },
  });
  // `duplex` is required by Workers for a stream body but is missing from the DOM typings.
  const init: RequestInit & { duplex: "half" } = {
    body: request.body.pipeThrough(counter),
    duplex: "half",
  };
  return {
    request: new Request(request, init),
    exceeded: () => exceeded,
  };
}

/**
 * The generated `_headers` gives every path under `/assets/*` the one-year `immutable` cache header,
 * and Nitro's Worker answers those paths through the assets binding, so a missing file would be
 * a 404 that browsers and the edge cache for a year (a deploy then could not fix a stale link).
 * Only a response that exists may be immutable: a 404 gets `no-cache`.
 */
function withoutImmutable404(response: Response): Response {
  if (
    response.status !== 404 ||
    !response.headers.get("cache-control")?.includes("immutable")
  ) {
    return response;
  }
  const headers = new Headers(response.headers);
  headers.set("cache-control", "no-cache");
  return new Response(response.body, {
    status: response.status,
    statusText: response.statusText,
    headers,
  });
}

/**
 * Worker entry for the `cloudflare_module` build: Nitro's own handler, behind a body cap.
 * Nitro buffers the whole body (`arrayBuffer()`) before any plugin or route runs, so without
 * this cap a large POST to any route could exhaust the 128 MB isolate shared by all tenants.
 * A declared `content-length` over the cap is refused unread; a chunked body is counted while
 * it streams and aborted past the cap.
 */
export default {
  ...handler,
  async fetch(
    request: Request,
    env: unknown,
    context: unknown,
  ): Promise<Response> {
    const capped = capBody(request);
    if (capped.exceeded()) return tooLarge();
    try {
      return withoutImmutable404(
        await handler.fetch(capped.request, env, context),
      );
    } catch (error) {
      if (capped.exceeded()) return tooLarge();
      throw error;
    }
  },
};
