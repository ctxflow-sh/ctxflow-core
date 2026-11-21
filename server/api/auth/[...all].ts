/** Better Auth handler: every /api/auth/* request. */
export default defineEventHandler((event) =>
  useAuth().handler(toWebRequest(event)),
);
