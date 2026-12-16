import { appendResponseHeader } from "h3";
import type { H3Event } from "h3";
import { APIError } from "better-auth/api";
import { CLIENT_IP_HEADER } from "../../auth/client-ip";
import { userHasPassword } from "../../auth/auth.service";
import { alreadySetUp, signupClosed } from "../../errors";
import {
  assertFirstAdminSetup,
  authMethods,
  passwordSignupAllowedFor,
  useAuth,
} from "../../http/auth";
import { os } from "../base";
import { session } from "../middleware";

/** The account a password sign-up creates. */
interface NewAccount {
  name: string;
  email: string;
  password: string;
}

/** The entry point of a sign-up: the first admin of an empty instance, or the holder of an invitation. */
type EntryPoint = { kind: "setup" } | { kind: "join"; invitationId: string };

/**
 * Creates the account through Better Auth and signs the user in (its session cookie goes to the
 * response). The entry point decides the refusals: `setup` asks the setup rule (`assertFirstAdminSetup`,
 * which says why it refuses) and, when Better Auth then refuses, answers `already_set_up`; `join`
 * asks whether the invitation allows a password sign-up and answers `signup_closed` otherwise, and
 * also when Better Auth refuses. The rule is asked first so a refusal costs no hashing and never
 * reveals whether the email has an account; Better Auth's user-create hook enforces it again for both.
 */
async function signUp(event: H3Event, input: NewAccount, entry: EntryPoint) {
  const email = input.email.toLowerCase();
  if (entry.kind === "setup") {
    await assertFirstAdminSetup(email);
  } else if (!(await passwordSignupAllowedFor(email, entry.invitationId))) {
    throw signupClosed();
  }
  const headers = new Headers(event.headers);
  headers.delete(CLIENT_IP_HEADER);
  if (event.context.clientIp) {
    headers.set(CLIENT_IP_HEADER, event.context.clientIp);
  }
  try {
    const { headers: responseHeaders, response } =
      await useAuth().api.signUpEmail({
        body: {
          name: input.name,
          email,
          password: input.password,
          ...(entry.kind === "join"
            ? { invitationId: entry.invitationId }
            : {}),
        },
        headers,
        returnHeaders: true,
      });
    for (const cookie of responseHeaders.getSetCookie()) {
      appendResponseHeader(event, "set-cookie", cookie);
    }
    return { userId: response.user.id };
  } catch (error) {
    if (error instanceof APIError) {
      throw entry.kind === "setup" ? alreadySetUp() : signupClosed();
    }
    throw error;
  }
}

export const authRouter = {
  setup: {
    create: os.auth.setup.create.handler(({ input, context }) =>
      signUp(context.event, input, { kind: "setup" }),
    ),
  },
  join: {
    create: os.auth.join.create.handler(({ input, context }) =>
      signUp(context.event, input, {
        kind: "join",
        invitationId: input.invitationId,
      }),
    ),
  },
  password: {
    get: os.auth.password.get.use(session()).handler(async ({ context }) => {
      const enabled = authMethods().includes("password");
      return {
        enabled,
        set: enabled && (await userHasPassword(context.auth.user.id)),
      };
    }),
  },
};
