/** The part of Nitro's Cloudflare module entry that `entry.ts` wraps; the rest is passed through. */
declare module "nitropack/presets/cloudflare/runtime/cloudflare-module" {
  const handler: {
    fetch(request: Request, env: unknown, context: unknown): Promise<Response>;
  };
  export default handler;
}
