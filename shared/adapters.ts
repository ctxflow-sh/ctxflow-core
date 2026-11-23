import { z } from "zod";

/** True when a string holds U+0000 or a lone surrogate (not storable in jsonb). */
function isUnstorableString(value: string): boolean {
  for (let i = 0; i < value.length; i++) {
    const c = value.charCodeAt(i);
    if (c === 0) return true;
    if (c >= 0xdc00 && c <= 0xdfff) return true;
    if (c >= 0xd800 && c <= 0xdbff) {
      const next = value.charCodeAt(i + 1);
      if (!(next >= 0xdc00 && next <= 0xdfff)) return true;
      i++;
    }
  }
  return false;
}

/** True when a string or key anywhere in a JSON value is unstorable. */
function hasUnstorableText(value: unknown): boolean {
  if (typeof value === "string") return isUnstorableString(value);
  if (Array.isArray(value)) return value.some(hasUnstorableText);
  if (typeof value === "object" && value !== null) {
    return Object.entries(value).some(
      ([k, v]) => isUnstorableString(k) || hasUnstorableText(v),
    );
  }
  return false;
}

/** An adapter document: a JSON object, validated against the semconv adapter schema at publish. */
export const adapterDocumentSchema = z
  .record(z.string(), z.json())
  .refine((doc) => !hasUnstorableText(doc), {
    message: "Strings must not contain U+0000 or lone surrogates",
  });
export type AdapterDocument = z.infer<typeof adapterDocumentSchema>;

/** Body of `POST .../adapters` and `PUT .../adapters/:adapterId/draft`. */
export const adapterDraftBodySchema = z.object({
  document: adapterDocumentSchema,
});

/** Body of `POST .../adapters/:adapterId/publish`: the draft (id and content digest) the caller reviewed. */
export const publishAdapterBodySchema = z.object({
  draftId: z.string().min(1),
  /** `digest` of the draft as the caller read it: the publish is refused if the content changed. */
  digest: z.string().regex(/^[0-9a-f]{16}$/),
});

/** Signature algorithm of every published version. */
export const ADAPTER_SIGNATURE_ALGORITHM = "Ed25519" as const;

/** One version of an adapter as the management API lists it. */
export const adapterVersionSchema = z.object({
  id: z.string(),
  adapterId: z.string(),
  status: z.enum(["draft", "published"]),
  document: adapterDocumentSchema,
  /** `<name>@<version>+<digest>`; null while a draft. */
  configVersion: z.string().nullable(),
  /** First 16 hex of sha256 of the JCS bytes of the document (also set on a draft, at save). */
  digest: z.string().nullable(),
  /** Base64 Ed25519 signature over the JCS bytes of the document; null while a draft. */
  signature: z.string().nullable(),
  /** Id of the signing key (see README); null while a draft. */
  keyId: z.string().nullable(),
  /** `$id` of the adapter schema that validated the document; null while a draft. */
  schemaId: z.string().nullable(),
  createdAt: z.iso.datetime(),
  publishedAt: z.iso.datetime().nullable(),
});
export type AdapterVersion = z.infer<typeof adapterVersionSchema>;

/** An adapter with its open draft and its latest published version. */
export const adapterSummarySchema = z.object({
  id: z.string(),
  name: z.string(),
  kind: z.string(),
  createdAt: z.iso.datetime(),
  draft: adapterVersionSchema.nullable(),
  published: adapterVersionSchema.nullable(),
});
export type AdapterSummary = z.infer<typeof adapterSummarySchema>;

/**
 * One published adapter in `GET /v1/adapters`: what a worker verifies and applies. A worker must
 * trust only what the signature covers: `document` (and so its `name` and `kind`). The other
 * fields are not signed; `configVersion` is derived from the document.
 */
const publishedAdapterSchema = z.object({
  name: z.string(),
  kind: z.string(),
  configVersion: z.string(),
  document: adapterDocumentSchema,
  signatureAlgorithm: z.literal(ADAPTER_SIGNATURE_ALGORITHM),
  /** Base64 Ed25519 signature over the JCS bytes of `document`. */
  signature: z.string(),
  keyId: z.string(),
  /** `$id` of the adapter schema that validated the document at publish. */
  schemaId: z.string(),
});
export type PublishedAdapter = z.infer<typeof publishedAdapterSchema>;

/** Response of `GET /v1/adapters`. */
export const publishedAdaptersResponseSchema = z.object({
  adapters: z.array(publishedAdapterSchema),
});
export type PublishedAdaptersResponse = z.infer<
  typeof publishedAdaptersResponseSchema
>;
