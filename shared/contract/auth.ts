/**
 * Contract of the account entry points that Better Auth does not serve: creating an account with a
 * password (only the first admin of an empty instance, or a person with an invitation id), and
 * whether the signed-in user has a password.
 */
import { z } from "zod";
import { passwordSchema } from "../instance";
import { errors, sessionErrors } from "./errors";
import { noInput, route } from "./conventions";

const newAccountSchema = z.object({
  name: z.string().trim().min(1).max(100),
  email: z.email().max(254),
  password: passwordSchema,
});

const createdAccountSchema = z.object({ userId: z.string() });

export const authContract = {
  setup: {
    create: route({
      method: "POST",
      path: "/auth/setup",
      operationId: "createFirstAdmin",
      tags: ["Auth"],
      summary: "Create the first admin account with a password",
      description:
        "Public (no session). Allowed only while no user exists and the email is in `CTXFLOW_INSTANCE_ADMINS`, with password sign-in enabled. Signs the new user in (session cookie). Refusals: 403 `signup_closed` when password sign-in is off, 403 `not_instance_admin` for an email that the list does not have, 409 `already_set_up` when a user exists.",
    })
      .meta({ status: "done", audience: "internal" })
      .input(newAccountSchema)
      .output(createdAccountSchema)
      .errors({
        SIGNUP_CLOSED: errors.SIGNUP_CLOSED,
        NOT_INSTANCE_ADMIN: errors.NOT_INSTANCE_ADMIN,
        ALREADY_SET_UP: errors.ALREADY_SET_UP,
        VALIDATION: errors.VALIDATION,
      }),
  },
  join: {
    create: route({
      method: "POST",
      path: "/auth/join",
      operationId: "joinWithInvitation",
      tags: ["Auth"],
      summary: "Create an account with a password from an invitation",
      description:
        "Public (no session). The invitation must be pending, unexpired and sent to the email; the id is the proof. Signs the new user in (session cookie); the invitation is then accepted as usual. Every refusal, including an email that already has an account, is the same 403 `signup_closed`.",
    })
      .meta({ status: "done", audience: "internal" })
      .input(newAccountSchema.extend({ invitationId: z.string().min(1) }))
      .output(createdAccountSchema)
      .errors({
        SIGNUP_CLOSED: errors.SIGNUP_CLOSED,
        VALIDATION: errors.VALIDATION,
      }),
  },
  password: {
    get: route({
      method: "GET",
      path: "/auth/password",
      operationId: "getPasswordStatus",
      tags: ["Auth"],
      summary: "Whether the signed-in user can change a password",
      description:
        "`enabled`: password sign-in is on for the instance. `set`: the account has a password.",
    })
      .meta({ status: "done", audience: "internal" })
      .input(noInput)
      .output(z.object({ enabled: z.boolean(), set: z.boolean() }))
      .errors(sessionErrors),
  },
};
