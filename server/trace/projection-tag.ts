import { SEMCONV_VERSION } from "../semconv";

/**
 * Version of the code that writes `span` from the ledger: the compatibility table (`semconv/dialects`), `toCanonical`
 * and the unpacker. Bump it when any of them changes what a span row holds.
 */
const PROJECTION_VERSION = "2";

/**
 * `span_rebuild_cursor.projection_tag` of the running code. A chain written with another tag needs a full
 * re-projection, which `pnpm span:rebuild` does. It also changes with the semconv the core was synced to.
 */
export const PROJECTION_TAG = `span-projection@${PROJECTION_VERSION}+semconv@${SEMCONV_VERSION}`;
