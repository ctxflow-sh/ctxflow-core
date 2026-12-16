import { appendResponseHeader } from "h3";
import type { H3Event } from "h3";
import { APIError } from "better-auth/api";
import { CLIENT_IP_HEADER } from "../../auth/client-ip";
import { userHasPassword } from "../../auth/auth.service";
import { signupClosed } from "../../errors";
import {
  authMethods,
  passwordSignupAllowedFor,
  useAuth,
} from "../../http/auth";
import { os } from "../base";
import { session } from "../middleware";

/** A password sign-up as the entry points state it; `invitationId` is absent for the first admin. */
interface NewAccount {
  name: string;
  email: string;
  password: string;
  invitationId?: string;
}

/**
 * Creates the account through Better Auth and signs the user in (its session cookie goes to the
 * response). The rule is asked first so a refusal costs no hashing and never reveals whether the
 * email has an account; Better Auth's user-create hook asks it again. After that, any refusal of
 * Better Auth (an existing account) is the same `signup_closed`.
 */
async function signUp(event: H3Event, input: NewAccount) {
  const email = input.email.toLowerCase();
  if (!(await passwordSignupAllowedFor(email, input.invitationId))) {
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
          ...(input.invitationId === undefined
            ? {}
            : { invitationId: input.invitationId }),
        },
        headers,
        returnHeaders: true,
      });
    for (const cookie of responseHeaders.getSetCookie()) {
      appendResponseHeader(event, "set-cookie", cookie);
    }
    return { userId: response.user.id };
  } catch (error) {
    if (error instanceof APIError) throw signupClosed();
    throw error;
  }
}

export const authRouter = {
  setup: {
    create: os.auth.setup.create.handler(({ input, context }) =>
      signUp(context.event, input),
    ),
  },
  join: {
    create: os.auth.join.create.handler(({ input, context }) =>
      signUp(context.event, input),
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
