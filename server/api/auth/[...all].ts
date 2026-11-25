import { withClientIp } from "../../auth/client-ip";

/** Better Auth handler: every /api/auth/* request. */
export default defineEventHandler((event) =>
  useAuth().handler(withClientIp(toWebRequest(event), event.context.clientIp)),
);
