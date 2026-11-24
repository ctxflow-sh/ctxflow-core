import type { ValidateFunction } from "ajv";

/** Precompiled validator (see `scripts/compile-validators.ts`). */
declare const validate: ValidateFunction;
export default validate;
