// Precompiles the JSON Schema validators into server/semconv/*.validator.generated.mjs.
// Ajv compiles with `new Function`, which Cloudflare Workers forbids; the standalone code is plain JS.
// Usage: pnpm schemas:compile   (also run by pnpm semconv:sync)
import { readFileSync, writeFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { createRequire } from "node:module";
import { Ajv2020 } from "ajv/dist/2020.js";
import standalone from "ajv/dist/standalone/index.js";

const ucs2length: (value: string) => number = createRequire(import.meta.url)(
  "ajv/dist/runtime/ucs2length",
).default;

const DIR = resolve(
  dirname(fileURLToPath(import.meta.url)),
  "../server/semconv",
);

/** Schema file, output name and Ajv's `allErrors` of each validator (as the runtime call sites had them). */
const VALIDATORS = [
  { schema: "attributes.schema.json", name: "attributes", allErrors: false },
  { schema: "adapter.schema.json", name: "adapter", allErrors: true },
] as const;

for (const { schema, name, allErrors } of VALIDATORS) {
  const document: unknown = JSON.parse(
    readFileSync(resolve(DIR, schema), "utf8"),
  );
  if (typeof document !== "object" || document === null) {
    throw new Error(`${schema} is not a JSON Schema object`);
  }
  const ajv = new Ajv2020({ allErrors, code: { source: true, esm: true } });
  // Ajv's ESM output still calls `require` for its runtime helper: inline its source instead.
  const source = standalone
    .default(ajv, ajv.compile(document))
    .replace(
      /require\("ajv\/dist\/runtime\/([^"]+)"\)\.default/g,
      (_match, helper: string) => {
        if (helper !== "ucs2length")
          throw new Error(`unexpected helper ${helper}`);
        return `(${ucs2length.toString()})`;
      },
    );
  const out = `${name}.validator.generated.mjs`;
  writeFileSync(
    resolve(DIR, out),
    `// Generated from ${schema} by scripts/compile-validators.ts, do not edit; run pnpm schemas:compile\n${source}\n`,
  );
  console.log(`wrote server/semconv/${out}`);
}
