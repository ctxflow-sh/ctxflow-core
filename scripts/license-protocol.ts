/** The wire of the license server the stub stands in for: the bodies of `POST /v1/activate` and `POST /v1/renew`. It is not part of the core's API. */
import { z } from "zod";

/**
 * Value of one limit in a license cert or a grant: a positive integer, or null for "no limit"
 * (which overrides a value set in the configuration). A name that is absent defers to the configuration.
 */
export const limitValueSchema = z.number().int().positive().nullable();

/** Fields the instance sends to the license server on every call. */
const instanceCallFields = {
  instance_id: z.string().min(1),
  domain: z.string().min(1),
  version: z.string().min(1),
};

/** Body of `POST /v1/activate`: a license key or the token of an activation link. */
export const activateRequestSchema = z.union([
  z.object({ key: z.string().min(1), ...instanceCallFields }),
  z.object({ activation_token: z.string().min(1), ...instanceCallFields }),
]);

/** Body of `POST /v1/renew`. */
export const renewRequestSchema = z.object({
  renewal_token: z.string().min(1),
  ...instanceCallFields,
});
