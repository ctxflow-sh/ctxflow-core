/**
 * Sample data of the adapters mockup (R4 H1), typed with the real contract of `shared/adapters.ts`.
 * Story: the production environment has one pgvector index adapter and one S3 source adapter; the
 * index adapter has a published v1 and a draft of v2 that the operator is about to publish.
 */
import type {
  AdapterDocument,
  AdapterSummary,
  AdapterVersion,
} from "#shared/adapters";

export const ENV_NAME = "prod";
export const KEY_ID = "9f2c41e07ab3d518";
export const SCHEMA_ID = "urn:ctxflow:semconv:0.1.0:adapter";

/** Index adapter v1 (published). */
export const DOC_INDEX_V1: AdapterDocument = {
  kind: "index",
  name: "kb-pgvector",
  version: "1",
  connection: "kb_db",
  level: "N1",
  table: "kb_chunks",
  view: "ctxflow_kb_chunks",
  id_column: "chunk_id",
  version_from: { column: "updated_at" },
  c1: {
    "ctxflow.source_id": { column: "doc_path" },
    "ctxflow.source_version": { column: "meta", path: ["doc", "version"] },
  },
};

/** Index adapter v2 (the draft under review): N2 level and the source hash. */
export const DOC_INDEX_V2: AdapterDocument = {
  ...DOC_INDEX_V1,
  version: "2",
  level: "N2",
  c1: {
    "ctxflow.source_id": { column: "doc_path" },
    "ctxflow.source_version": { column: "meta", path: ["doc", "version"] },
    "ctxflow.source_hash": { column: "meta", path: ["doc", "sha256"] },
  },
};

/** A draft with mistakes, as the operator may have typed it (the 422 example). */
export const DOC_INDEX_BROKEN: AdapterDocument = {
  ...DOC_INDEX_V2,
  level: "N3",
  version_from: { path: ["updated_at"] },
  c1: {
    "ctxflow.source_id": { column: "doc_path", regex: "(?P<id>[a-z/]+)" },
    "ctxflow.source_hash": { column: "meta", path: ["doc", "sha256"] },
  },
};

/** Errors of the 422 on publish: the strings `adapterDocumentErrors` returns (`<path> <message>`). */
export const VALIDATION_ERRORS: string[] = [
  "/level must be equal to one of the allowed values",
  "/version_from must have required property 'column'",
  "/c1/ctxflow.source_id/regex is not a valid regular expression",
];

export const DOC_SOURCE: AdapterDocument = {
  kind: "source",
  name: "kb-docs",
  version: "3",
  connection: "kb_bucket",
  backend: "s3",
  level: "N2",
  prefix: "support/",
  include: ["*.md"],
  id_without_suffix: true,
};

/** First 16 hex of sha256 of the JCS bytes: sample values (the server computes them). */
export const DIGEST = {
  indexV1: "a3d10c94be7f2815",
  indexV2: "5dfe77c1a09b3e42",
  source3: "e84b2f6013c9d7a0",
  source2: "0c7a91d4f2e58b36",
} as const;

function version(
  v: Partial<AdapterVersion> & Pick<AdapterVersion, "id" | "adapterId">,
): AdapterVersion {
  return {
    status: "published",
    document: {},
    configVersion: null,
    digest: null,
    signature: null,
    keyId: null,
    schemaId: null,
    createdAt: "2026-11-18T10:00:00.000Z",
    publishedAt: null,
    ...v,
  };
}

/** A signed, frozen version. */
function published(
  id: string,
  adapterId: string,
  document: AdapterDocument,
  name: string,
  ver: string,
  digest: string,
  at: string,
): AdapterVersion {
  return version({
    id,
    adapterId,
    document,
    configVersion: `${name}@${ver}+${digest}`,
    digest,
    signature:
      "Zm9vYmFyLXNpZ25hdHVyZS1zYW1wbGUtb25seS1uby1yZWFsLWtleS1tYXRlcmlhbC1oZXJlLTAxMjM0NTY3ODk=",
    keyId: KEY_ID,
    schemaId: SCHEMA_ID,
    createdAt: at,
    publishedAt: at,
  });
}

const V1 = published(
  "av_101",
  "ad_kb",
  DOC_INDEX_V1,
  "kb-pgvector",
  "1",
  DIGEST.indexV1,
  "2026-11-18T10:22:41.000Z",
);
const DRAFT_V2 = version({
  id: "av_104",
  adapterId: "ad_kb",
  status: "draft",
  document: DOC_INDEX_V2,
  digest: DIGEST.indexV2,
  createdAt: "2026-11-24T08:05:12.000Z",
});
const SRC_V3 = published(
  "av_103",
  "ad_docs",
  DOC_SOURCE,
  "kb-docs",
  "3",
  DIGEST.source3,
  "2026-11-21T16:40:09.000Z",
);
const SRC_V2 = published(
  "av_102",
  "ad_docs",
  { ...DOC_SOURCE, version: "2", level: "N1" },
  "kb-docs",
  "2",
  DIGEST.source2,
  "2026-11-19T09:12:30.000Z",
);

/** `GET .../adapters`: every adapter with its open draft and latest published version. */
export const ADAPTERS: AdapterSummary[] = [
  {
    id: "ad_kb",
    name: "kb-pgvector",
    kind: "index",
    createdAt: "2026-11-18T09:58:00.000Z",
    draft: DRAFT_V2,
    published: V1,
  },
  {
    id: "ad_docs",
    name: "kb-docs",
    kind: "source",
    createdAt: "2026-11-19T09:05:00.000Z",
    draft: null,
    published: SRC_V3,
  },
  {
    id: "ad_orders",
    name: "orders-pgvector",
    kind: "index",
    createdAt: "2026-11-24T07:40:00.000Z",
    draft: version({
      id: "av_105",
      adapterId: "ad_orders",
      status: "draft",
      document: { kind: "index", name: "orders-pgvector", version: "1" },
      digest: "7b21c0e9d48a5f63",
      createdAt: "2026-11-24T07:40:00.000Z",
    }),
    published: null,
  },
];

/** `GET .../adapters/ad_kb/versions`: newest first, the open draft included. */
export const VERSIONS: AdapterVersion[] = [
  DRAFT_V2,
  V1,
  published(
    "av_100",
    "ad_kb",
    { ...DOC_INDEX_V1, version: "0" },
    "kb-pgvector",
    "0",
    "c19e4a7d30b86f52",
    "2026-11-18T09:58:00.000Z",
  ),
];

export const SOURCE_VERSIONS: AdapterVersion[] = [SRC_V3, SRC_V2];

/** Pretty JSON, the text the editor shows. */
export function pretty(doc: AdapterDocument): string {
  return JSON.stringify(doc, null, 2);
}

export type DiffKind = "same" | "add" | "del";
export interface DiffLine {
  kind: DiffKind;
  text: string;
}

/** Table of the longest common subsequence lengths of the suffixes of two line lists. */
function lcsTable(a: string[], b: string[]): (i: number, j: number) => number {
  const rows = Array.from({ length: a.length + 1 }, () =>
    new Array<number>(b.length + 1).fill(0),
  );
  const at = (i: number, j: number): number => rows[i]?.[j] ?? 0;
  for (let i = a.length - 1; i >= 0; i--) {
    for (let j = b.length - 1; j >= 0; j--) {
      const row = rows[i];
      if (row === undefined) continue;
      row[j] =
        a[i] === b[j]
          ? at(i + 1, j + 1) + 1
          : Math.max(at(i + 1, j), at(i, j + 1));
    }
  }
  return at;
}

/** Line diff (longest common subsequence) between two texts. */
export function diffLines(before: string, after: string): DiffLine[] {
  const a = before.split("\n");
  const b = after.split("\n");
  const at = lcsTable(a, b);
  const out: DiffLine[] = [];
  let i = 0;
  let j = 0;
  while (i < a.length || j < b.length) {
    const equal = i < a.length && j < b.length && a[i] === b[j];
    const take =
      j < b.length && (i === a.length || at(i, j + 1) >= at(i + 1, j));
    if (equal) {
      out.push({ kind: "same", text: a[i] ?? "" });
      i++;
      j++;
    } else if (take) {
      out.push({ kind: "add", text: b[j] ?? "" });
      j++;
    } else {
      out.push({ kind: "del", text: a[i] ?? "" });
      i++;
    }
  }
  return out;
}

/**
 * Line (1-based) of a 422 error in the editor text: the line of the deepest key of its path that
 * the text holds. The server gives the path only (`/c1/ctxflow.source_id/regex`), no line.
 */
export function lineOfPath(text: string, path: string): number | null {
  const keys = path.split("/").filter((k) => k !== "");
  const lines = text.split("\n");
  let found: number | null = null;
  let from = 0;
  for (const key of keys) {
    const idx = lines.findIndex(
      (l, n) => n >= from && l.trimStart().startsWith(`"${key}"`),
    );
    if (idx === -1) break;
    found = idx + 1;
    from = idx;
  }
  return found;
}

export interface PathError {
  path: string;
  message: string;
  line: number | null;
}

/** Splits `/a/b message` into path and message and finds its line in `text`. */
export function parseErrors(errors: string[], text: string): PathError[] {
  return errors.map((e) => {
    const space = e.indexOf(" ");
    const path = e.startsWith("/") && space > 0 ? e.slice(0, space) : "/";
    const message = space > 0 && path !== "/" ? e.slice(space + 1) : e;
    return { path, message, line: lineOfPath(text, path) };
  });
}
