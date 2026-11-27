import { createAuth, type Auth } from "../auth";
import { useDb } from "./db";
import { perRequest } from "./request-scope";

/** Better Auth instance: shared on Node, one per request on Workers (its adapter holds the DB client). */
export const useAuth: () => Auth = perRequest(() => createAuth(useDb()));
