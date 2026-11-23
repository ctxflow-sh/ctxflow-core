import Ajv2020 from "ajv/dist/2020.js";
import {
  adapterDocumentSchema,
  adapterVersionSchema,
  type AdapterDocument,
  type AdapterVersion,
} from "#shared/adapters";
import { canonicalJson, jsonValueSchema, sha256Hex } from "../ledger/canonical";
import { ADAPTER_SCHEMA } from "../semconv";
import { loadSigningKey, signBytes } from "./signing";

/** Length of the digest in `config_version`: hex chars of the sha256. */
const DIGEST_LENGTH = 16;

const validateAdapter = new Ajv2020({ allErrors: true }).compile(
  ADAPTER_SCHEMA,
);

/** Messages of the schema errors of a document, or an empty list when it is valid. */
export function adapterDocumentErrors(document: AdapterDocument): string[] {
  if (validateAdapter(document)) return [];
  return (validateAdapter.errors ?? []).map(
    (e) => `${e.instancePath || "/"} ${e.message ?? "is invalid"}`,
  );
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
  const digest = sha256Hex(canonical).slice(0, DIGEST_LENGTH);
  return {
    canonical,
    digest,
    configVersion: `${name}@${version}+${digest}`,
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
