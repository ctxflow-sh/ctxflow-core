/** The error envelope of every error under `/api/v1`: the code is one of the API's, and its status is the catalogue's. */
import { z } from "zod";
import {
  ERROR_CODES,
  type ErrorCode,
} from "../../shared/generated/error-codes";

function isErrorCode(code: string): code is ErrorCode {
  return code in ERROR_CODES;
}

export const errorEnvelope = z
  .object({
    defined: z.boolean(),
    code: z.string().refine(isErrorCode, "not a code of the API"),
    status: z.number(),
    message: z.string(),
    data: z.unknown().optional(),
  })
  .refine(
    (e) => !isErrorCode(e.code) || ERROR_CODES[e.code].status === e.status,
    "the status is not the one of the code",
  );
