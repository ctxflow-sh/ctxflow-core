import Ajv2020, { type ValidateFunction } from "ajv/dist/2020.js";
import { z } from "zod";
import {
  adapterDocumentSchema,
  adapterVersionSchema,
  type AdapterDocument,
  type AdapterVersion,
  type UnavailableReason,
} from "#shared/adapters";
import { canonicalJson, jsonValueSchema, sha256Hex } from "../ledger/canonical";
import { ADAPTER_SCHEMA } from "../semconv";
import { loadSigningKey, signBytes } from "./signing";
import { log } from "../log";

/** Length of the digest in `config_version`: hex chars of the sha256. */
const DIGEST_LENGTH = 16;

/** The adapter schema cannot be compiled: a deployment error, not a client error. */
class AdapterSchemaError extends Error {}

let compiled: ValidateFunction | undefined;

/** Compiles the adapter schema on first use, so a schema Ajv rejects never breaks module load. */
function validator(): ValidateFunction {
  if (compiled) return compiled;
  try {
    compiled = new Ajv2020({ allErrors: true }).compile(ADAPTER_SCHEMA);
  } catch (error) {
    throw new AdapterSchemaError(
      `the adapter schema cannot be compiled: ${error instanceof Error ? error.message : String(error)}`,
    );
  }
  return compiled;
}

/** `$id` of the adapter schema that validates documents (its semconv version). */
export const ADAPTER_SCHEMA_ID: string = z
  .object({ $id: z.string() })
  .parse(ADAPTER_SCHEMA).$id;

/** A branch of the adapter schema: the `kind` it is for and its `name` pattern, when it has one. */
const branchRule = z.object({
  properties: z.object({
    kind: z.object({ const: z.string() }),
    name: z.object({ pattern: z.string() }),
  }),
});

/** What the schema says about the identity of an adapter: `kind` enum and a `name` pattern per kind. */
const identityRules = z
  .object({
    properties: z.object({ kind: z.object({ enum: z.array(z.string()) }) }),
    $defs: z.record(z.string(), z.unknown()),
  })
  .parse(ADAPTER_SCHEMA);

/** `name` pattern of the schema branch for `kind`, or undefined when no branch declares one. */
function namePattern(kind: string): string | undefined {
  for (const def of Object.values(identityRules.$defs)) {
    const rule = branchRule.safeParse(def);
    if (rule.success && rule.data.properties.kind.const === kind) {
      return rule.data.properties.name.pattern;
    }
  }
  return undefined;
}

/** Errors when `name` or `kind` break the schema's rules for them; empty when both are fine. */
export function identityErrors(name: string, kind: string): string[] {
  const kinds = identityRules.properties.kind.enum;
  if (!kinds.includes(kind)) {
    return [`kind must be one of: ${kinds.join(", ")}`];
  }
  const pattern = namePattern(kind);
  return pattern === undefined || new RegExp(pattern).test(name)
    ? []
    : [`name must match ${pattern}`];
}

/** Every string under a `regex` key, at any depth, with its JSON pointer. */
function regexFields(
  value: unknown,
  path: string,
  out: { path: string; pattern: string }[],
): void {
  if (Array.isArray(value)) {
    value.forEach((v, i) => regexFields(v, `${path}/${i}`, out));
  } else if (typeof value === "object" && value !== null) {
    for (const [k, v] of Object.entries(value)) {
      if (k === "regex" && typeof v === "string") {
        out.push({ path: `${path}/${k}`, pattern: v });
      } else regexFields(v, `${path}/${k}`, out);
    }
  }
}

/**
 * Messages of the schema errors of a document, plus every `regex` field that JS `RegExp` cannot
 * compile (a compatibility pre-check: the edge matches with Python `regex` and a timeout). Empty
 * when the document is valid. Throws {@link AdapterSchemaError} when the schema cannot compile.
 */
function adapterDocumentErrors(document: AdapterDocument): string[] {
  const validate = validator();
  const errors = validate(document)
    ? []
    : (validate.errors ?? []).map(
        (e) => `${e.instancePath || "/"} ${e.message ?? "is invalid"}`,
      );
  const fields: { path: string; pattern: string }[] = [];
  regexFields(document, "", fields);
  for (const { path, pattern } of fields) {
    try {
      new RegExp(pattern);
    } catch {
      errors.push(`${path} is not a valid regular expression`);
    }
  }
  return errors;
}

/** JCS digest of a document: first 16 hex of the sha256 of its canonical UTF-8 bytes. */
export function documentDigest(document: AdapterDocument): string {
  return sha256Hex(canonicalJson(jsonValueSchema.parse(document))).slice(
    0,
    DIGEST_LENGTH,
  );
}

/** `config_version` of a document: `<name>@<version>+<digest>`. */
export function configVersionOf(
  name: string,
  version: string,
  digest: string,
): string {
  return `${name}@${version}+${digest}`;
}

/** Maps an uncompilable adapter schema to 503 (a deployment error). */
export function guardSchema<T>(run: () => T): T {
  try {
    return run();
  } catch (error) {
    if (error instanceof AdapterSchemaError) {
      log.error(`adapters: ${error.message}`);
      throw createError({
        statusCode: 503,
        statusMessage: "Adapter schema is not usable",
        data: { reason: "schema" satisfies UnavailableReason },
      });
    }
    throw error;
  }
}

/**
 * The checks of a publish, without signing: the schema and regex errors, a string `version`, and
 * the fixed `name` and `kind` of the adapter. Throws 422 (`data.errors`, each `<json pointer>
 * <message>`) when any fails, 503 for an uncompilable schema; returns the `version` otherwise.
 * Shared by publish and validate, so the two can never disagree.
 */
export function assertPublishable(
  document: AdapterDocument,
  adapter: { name: string; kind: string },
): { version: string } {
  const errors = guardSchema(() => adapterDocumentErrors(document));
  const version = document.version;
  if (typeof version !== "string") {
    errors.push("/version must be a string");
  }
  if (document.name !== adapter.name) {
    errors.push(`/name must stay "${adapter.name}"`);
  }
  if (document.kind !== adapter.kind) {
    errors.push(`/kind must stay "${adapter.kind}"`);
  }
  if (errors.length > 0 || typeof version !== "string") {
    throw createError({
      statusCode: 422,
      statusMessage: "Invalid adapter document",
      data: { errors },
    });
  }
  return { version };
}

/** A document after validation, canonicalization and signature. */
export interface SignedDocument {
  canonical: string;
  digest: string;
  configVersion: string;
  signature: string;
  keyId: string;
}

/**
 * Canonicalizes (RFC 8785) and signs a validated document: the signature covers exactly the UTF-8
 * bytes of the canonical text, and `config_version` is `<name>@<version>+<digest>` with the digest
 * the first 16 hex of the sha256 of those same bytes. Throws `SigningKeyError` without a key.
 */
export function signDocument(
  document: AdapterDocument,
  name: string,
  version: string,
): SignedDocument {
  const key = loadSigningKey();
  const canonical = canonicalJson(jsonValueSchema.parse(document));
  const digest = documentDigest(document);
  return {
    canonical,
    digest,
    configVersion: configVersionOf(name, version, digest),
    signature: signBytes(key, Buffer.from(canonical, "utf8")),
    keyId: key.keyId,
  };
}

/** Name and kind of a document, or null when either is not a string. */
export function nameAndKind(
  document: AdapterDocument,
): { name: string; kind: string } | null {
  const { name, kind } = document;
  return typeof name === "string" && typeof kind === "string"
    ? { name, kind }
    : null;
}

/** Wire shape of an `adapter_version` row; validates what the `jsonb` and text columns hold. */
export function toAdapterVersion(row: {
  id: string;
  adapterId: string;
  status: string;
  document: unknown;
  configVersion: string | null;
  digest: string | null;
  signature: string | null;
  keyId: string | null;
  schemaId: string | null;
  createdAt: Date;
  publishedAt: Date | null;
}): AdapterVersion {
  return adapterVersionSchema.parse({
    ...row,
    createdAt: row.createdAt.toISOString(),
    publishedAt: row.publishedAt?.toISOString() ?? null,
  });
}

/** Reads a stored `jsonb` document back as an object. */
export function documentOf(value: unknown): AdapterDocument {
  return adapterDocumentSchema.parse(value);
}
