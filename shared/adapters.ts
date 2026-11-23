import { z } from "zod";

/** An adapter document: a JSON object, validated against the semconv adapter schema at publish. */
export const adapterDocumentSchema = z.record(z.string(), z.json());
export type AdapterDocument = z.infer<typeof adapterDocumentSchema>;

/** Body of `POST .../adapters` and `PUT .../adapters/:adapterId/draft`. */
export const adapterDraftBodySchema = z.object({
  document: adapterDocumentSchema,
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
  /** First 16 hex of sha256 of the JCS bytes of the document; null while a draft. */
  digest: z.string().nullable(),
  /** Base64 Ed25519 signature over the JCS bytes of the document; null while a draft. */
  signature: z.string().nullable(),
  /** Id of the signing key (see README); null while a draft. */
  keyId: z.string().nullable(),
  createdAt: z.iso.datetime(),
  publishedAt: z.iso.datetime().nullable(),
});
export type AdapterVersion = z.infer<typeof adapterVersionSchema>;

/** An adapter with its open draft and its latest published version. */
export interface AdapterSummary {
  id: string;
  name: string;
  kind: string;
  /** ISO 8601, as sent over the wire. */
  createdAt: string;
  draft: AdapterVersion | null;
  published: AdapterVersion | null;
}

/** One published adapter in `GET /v1/adapters`: what a worker verifies and applies. */
export interface PublishedAdapter {
  name: string;
  kind: string;
  /** `<name>@<version>+<digest>`. */
  configVersion: string;
  document: AdapterDocument;
  signatureAlgorithm: typeof ADAPTER_SIGNATURE_ALGORITHM;
  /** Base64 Ed25519 signature over the JCS bytes of `document`. */
  signature: string;
  keyId: string;
}

/** Response of `GET /v1/adapters`. */
export interface PublishedAdaptersResponse {
  adapters: PublishedAdapter[];
}
