import { OAUTH_CONSENT_PATH } from "#shared/oauth";
import { ApiError } from "@/lib/errors";

/** Query parameter the authorization server sets once the organization step is done: the page then asks for the approval. */
const POST_LOGIN_CLEARED_PARAM = "ba_pl";

/** The text of a string member of an unknown JSON value, or undefined. */
function textOf(value: unknown, key: string): string | undefined {
  if (typeof value !== "object" || value === null) return undefined;
  const member: unknown = Object.fromEntries(Object.entries(value))[key];
  return typeof member === "string" && member !== "" ? member : undefined;
}

/** True when the page was opened for the approval, false when it was opened to choose the organization first. */
export function isApprovalStep(search: string): boolean {
  return new URLSearchParams(search).has(POST_LOGIN_CLEARED_PARAM);
}

/**
 * POSTs one step to the authorization server and returns the address to go to next. `search` is the
 * signed query of the page (`location.search`): it is what ties the answer to the request of the app.
 * A plain `fetch`: the auth client would follow the redirect on its own, and the page decides where to go.
 */
async function post(
  path: string,
  body: { accept?: boolean; postLogin?: boolean },
  search: string,
): Promise<string> {
  const res = await fetch(`/api/auth${path}`, {
    method: "POST",
    headers: { "content-type": "application/json" },
    body: JSON.stringify({ ...body, oauth_query: search.replace(/^\?/, "") }),
  });
  const data: unknown = await res.json().catch(() => null);
  if (!res.ok) {
    const message =
      textOf(data, "error_description") ??
      textOf(data, "message") ??
      `The server answered ${res.status}.`;
    // A refusal says what the user can do about it: an `ApiError` is shown with its message.
    if (res.status === 403)
      throw new ApiError("FORBIDDEN", { status: res.status, message });
    throw new Error(message);
  }
  const url = textOf(data, "url");
  if (url === undefined) throw new Error("The server sent no next step.");
  return url;
}

/** The user said no: the address to go back to, with `error=access_denied`. */
export function denyConsent(search: string): Promise<string> {
  return post("/oauth2/consent", { accept: false }, search);
}

/**
 * The user approved: the address of the app, with the code. On the approval step it accepts. On the
 * organization step, or when the user changed the organization, it first resumes the request with the
 * chosen organization (the server comes back to this page) and then accepts: one click, one approval.
 */
export async function approveConsent(
  search: string,
  options: { resume: boolean },
): Promise<string> {
  if (!options.resume) {
    return post("/oauth2/consent", { accept: true }, search);
  }
  const next = await post("/oauth2/continue", { postLogin: true }, search);
  const target = new URL(next, location.origin);
  if (
    target.origin !== location.origin ||
    target.pathname !== OAUTH_CONSENT_PATH
  ) {
    // The user had approved this app for the organization before: the code is already on its way. Never the case for an
    // app that asks for the API, which gets the consent page on every sign-in.
    return next;
  }
  return post("/oauth2/consent", { accept: true }, target.search);
}

/**
 * Where to go after signing in when an app sent the user here: the authorization server writes the
 * signed request in the query of the login page, and the same address on `/oauth2/authorize` resumes it.
 * Undefined when the query is not a signed request, and when it asks to sign in again (`prompt` with
 * `login` or `create`, or `max_age`): the server answers such a request for a signed-in user with this
 * same login page, so resuming it would loop. Those prompts are unsupported for a signed-in user.
 */
export function oauthResumePath(search: string): string | undefined {
  const params = new URLSearchParams(search);
  if (!params.has("sig") || !params.has("client_id")) return undefined;
  // Read like the server does (split on spaces, trim each token): `login\t` is `login` to it.
  const prompts = (params.get("prompt") ?? "").split(" ").map((p) => p.trim());
  if (
    params.has("max_age") ||
    prompts.some((p) => p === "login" || p === "create")
  ) {
    return undefined;
  }
  return `/api/auth/oauth2/authorize?${params.toString()}`;
}

const RESUMED_KEY = "ctxflow.oauth.resumed";
/** Signed requests remembered as resumed; the oldest are dropped. */
const RESUMED_KEEP = 5;

/**
 * `oauthResumePath`, once per request in this tab: the first call for a request returns the
 * path and remembers the request (client, state, challenge, redirect), any later call returns undefined. A last defence against a loop
 * between the login page and the authorization server that the prompt check did not foresee. When
 * sessionStorage is not usable (private mode) it returns undefined: no resume rather than a loop.
 */
export function takeOAuthResume(search: string): string | undefined {
  const path = oauthResumePath(search);
  // Not `sig`: the server signs the query again on every redirect, so it changes on each visit.
  // The parts of the request that stay the same identify it.
  const params = new URLSearchParams(search);
  const requestKey = JSON.stringify(
    ["client_id", "state", "code_challenge", "redirect_uri"].map((name) =>
      params.get(name),
    ),
  );
  if (path === undefined) return undefined;
  try {
    const raw = sessionStorage.getItem(RESUMED_KEY);
    const parsed: unknown = raw === null ? [] : JSON.parse(raw);
    const seen = Array.isArray(parsed)
      ? parsed.filter((v): v is string => typeof v === "string")
      : [];
    if (seen.includes(requestKey)) return undefined;
    sessionStorage.setItem(
      RESUMED_KEY,
      JSON.stringify([...seen, requestKey].slice(-RESUMED_KEEP)),
    );
    return path;
  } catch {
    return undefined;
  }
}
