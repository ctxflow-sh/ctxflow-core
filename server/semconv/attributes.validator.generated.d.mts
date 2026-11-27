import type { ErrorObject } from "ajv";

/** Precompiled standalone validator (see `scripts/compile-validators.ts`): no schema attached. */
declare const validate: ((data: unknown) => boolean) & {
  errors?: ErrorObject[] | null;
};
export default validate;
