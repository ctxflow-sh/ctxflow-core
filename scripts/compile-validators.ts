// Precompiles the JSON Schema validators into server/semconv/*.validator.generated.mjs.
// Ajv compiles with `new Function`, which Cloudflare Workers forbids; the standalone code is plain JS.
// Usage: pnpm schemas:compile   (also run by pnpm semconv:sync)
import { readFileSync, writeFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { Ajv2020 } from "ajv/dist/2020.js";
import ucs2length from "ajv/dist/runtime/ucs2length.js";
import standalone from "ajv/dist/standalone/index.js";

const DIR = resolve(
  dirname(fileURLToPath(import.meta.url)),
  "../server/semconv",
);

type Schema = Record<string, unknown>;

/**
 * The attribute values: the registry schema without `propertyNames`. An unknown `ctxflow.*` key is
 * dropped at ingest (ADR-015), not rejected, so only the known keys are checked here.
 */
function attributeValues(document: Schema): Schema {
  return Object.fromEntries(
    Object.entries(document).filter(([key]) => key !== "propertyNames"),
  );
}

/**
 * The attribute names the registry knows: its `propertyNames` as a schema for one string (any
 * name when the registry declares none). A name it refuses is an unknown `ctxflow.*` key.
 */
function attributeNames(document: Schema): Schema {
  const names = document.propertyNames;
  const rules =
    typeof names === "object" && names !== null ? Object.entries(names) : [];
  return {
    $schema: document.$schema,
    $id: `${String(document.$id)}:names`,
    type: "string",
    ...Object.fromEntries(rules),
  };
}

/** Schema file, the part of it each validator checks, output name and Ajv's `allErrors`. */
const VALIDATORS = [
  {
    schema: "attributes.schema.json",
    pick: attributeValues,
    name: "attributes",
    allErrors: false,
  },
  {
    schema: "attributes.schema.json",
    pick: attributeNames,
    name: "attribute-names",
    allErrors: false,
  },
] as const;

for (const { schema, pick, name, allErrors } of VALIDATORS) {
  const document: unknown = JSON.parse(
    readFileSync(resolve(DIR, schema), "utf8"),
  );
  if (
    typeof document !== "object" ||
    document === null ||
    Array.isArray(document)
  ) {
    throw new Error(`${schema} is not a JSON Schema object`);
  }
  const ajv = new Ajv2020({ allErrors, code: { source: true, esm: true } });
  // Registry annotation (key marked `gated`); it carries no validation rule.
  ajv.addKeyword("x-ctxflow-gated");
  // Ajv's ESM output still calls `require` for its runtime helper: inline its source instead.
  const source = standalone
    .default(
      ajv,
      ajv.compile(pick(Object.fromEntries(Object.entries(document)))),
    )
    .replace(
      /require\("ajv\/dist\/runtime\/([^"]+)"\)\.default/g,
      (_match, helper: string) => {
        if (helper !== "ucs2length")
          throw new Error(`unexpected helper ${helper}`);
        return `(${ucs2length.default.toString()})`;
      },
    );
  const out = `${name}.validator.generated.mjs`;
  writeFileSync(
    resolve(DIR, out),
    `// Generated from ${schema} by scripts/compile-validators.ts, do not edit; run pnpm schemas:compile\n${source}\n`,
  );
  console.log(`wrote server/semconv/${out}`);
}
