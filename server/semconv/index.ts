// Core-facing surface of the generated semantic conventions.
// Code uses the TS data below; content-keys.json is kept for parity with other consumers and tools.
import attributesSchema from "./attributes.schema.json";

export {
  DIALECTS,
  FILTER_ALLOWED_KEYS,
  FILTER_ALLOWED_KEY_PATTERNS,
  SEMCONV_VERSION,
  contentKind,
  isContentKey,
} from "./generated";
export type {
  ContentKind,
  ContentKey,
  Dialect,
  DialectName,
} from "./generated";

/** JSON Schema of the span `attributes` object, ready for a validator. */
export const ATTRIBUTES_SCHEMA: object = attributesSchema;
