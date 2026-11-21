import { createAuth, type Auth } from "../auth";

let instance: Auth | undefined;

/** Shared Better Auth instance, created on first use. */
export function useAuth(): Auth {
  instance ??= createAuth(useDb());
  return instance;
}
