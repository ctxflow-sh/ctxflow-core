/**
 * What a generic step span (`ctxflow.step.name`, ADR-019, 7-2a wire) takes and gives. Pure: the
 * parallel `ctxflow.step.*` lists in, the artifacts and their derivation out, so the adapter and
 * the tests read the wire in one place.
 *
 * Position `i` of every list of a side describes the same artifact; the length of `*_ids` decides,
 * a list of another length is left out (`ignored`). A malformed derivation (counts of another
 * length than the outputs, a sum that is not the length of `output_derived_from`, an index outside
 * the inputs) is left out whole: no pair rows. Identity by basis: `declared` is `(kind, id)` with
 * the hash as version; `value` is a plain artifact (kind `''`, no version); `value_hash` is a plain
 * artifact whose id is the sha256 of the value, and that sha256 is the version, so it joins by hash.
 */
import {
  ArtifactBasis,
  STEP_INPUT_BASIS,
  STEP_INPUT_HASHES,
  STEP_INPUT_IDS,
  STEP_INPUT_KINDS,
  STEP_OUTPUT_BASIS,
  STEP_OUTPUT_DERIVED_COUNTS,
  STEP_OUTPUT_DERIVED_FROM,
  STEP_OUTPUT_HASHES,
  STEP_OUTPUT_IDS,
  STEP_OUTPUT_KINDS,
} from "../semconv/generated";
import type { ArtifactRefDraft, Attributes, StepDraft } from "./types";

/** What the wire of a generic step gives, ready for a `StepDraft`. */
export interface StepIO {
  inputs: ArtifactRefDraft[];
  outputs: ArtifactRefDraft[];
  derivation: Extract<StepDraft["derivation"], "all" | "explicit">;
  pairs: { input: ArtifactRefDraft; output: ArtifactRefDraft }[];
  /** Keys of the lists left out, in reading order. */
  ignored: string[];
}

const BASES: ReadonlySet<string> = new Set(Object.values(ArtifactBasis));

/** A string list as it came; a member that is not a string counts as `""`. Undefined when the key is absent or not a list. */
function stringList(a: Attributes, key: string): string[] | undefined {
  const value = a.json(key);
  if (!Array.isArray(value)) return undefined;
  return value.map((v) => (typeof v === "string" ? v : ""));
}

/** An int list as it came (ints arrive as decimal text, a whole double as a number); undefined when absent or not a list, a member that is no safe integer is `undefined`. */
function intList(
  a: Attributes,
  key: string,
): (number | undefined)[] | undefined {
  const value = a.json(key);
  if (!Array.isArray(value)) return undefined;
  return value.map((v) => {
    const n = typeof v === "string" && /^-?\d+$/.test(v) ? Number(v) : v;
    return typeof n === "number" && Number.isSafeInteger(n) ? n : undefined;
  });
}

interface SideKeys {
  ids: string;
  kinds: string;
  hashes: string;
  basis: string;
}

const INPUT_KEYS: SideKeys = {
  ids: STEP_INPUT_IDS,
  kinds: STEP_INPUT_KINDS,
  hashes: STEP_INPUT_HASHES,
  basis: STEP_INPUT_BASIS,
};
const OUTPUT_KEYS: SideKeys = {
  ids: STEP_OUTPUT_IDS,
  kinds: STEP_OUTPUT_KINDS,
  hashes: STEP_OUTPUT_HASHES,
  basis: STEP_OUTPUT_BASIS,
};

/** The artifact at one position, by basis; absent when it has no id. */
function refAt(
  id: string,
  kind: string,
  hash: string,
  declaredBasis: string | undefined,
): ArtifactRefDraft | undefined {
  if (id === "") return undefined;
  const given =
    declaredBasis !== undefined && BASES.has(declaredBasis)
      ? declaredBasis
      : undefined;
  const basis =
    given ?? (kind === "" ? ArtifactBasis.VALUE : ArtifactBasis.DECLARED);
  if (basis === ArtifactBasis.VALUE_HASH) {
    return { kind: "", ref: id, hash: id };
  }
  if (basis === ArtifactBasis.DECLARED && kind !== "") {
    return { kind, ref: id, ...(hash === "" ? {} : { hash }) };
  }
  return { kind: "", ref: id };
}

/** One side of a step: a slot per id (`undefined` for an empty id, so positions keep their meaning). */
function readSide(
  a: Attributes,
  keys: SideKeys,
  ignored: string[],
): (ArtifactRefDraft | undefined)[] {
  const ids = stringList(a, keys.ids) ?? [];
  const parallel = (key: string): string[] | undefined => {
    const list = stringList(a, key);
    if (list !== undefined && list.length !== ids.length) {
      ignored.push(key);
      return undefined;
    }
    return list;
  };
  const kinds = parallel(keys.kinds);
  const hashes = parallel(keys.hashes);
  const basis = parallel(keys.basis);
  return ids.map((id, i) => {
    const ref = refAt(id, kinds?.[i] ?? "", hashes?.[i] ?? "", basis?.[i]);
    return ref === undefined ? undefined : { ...ref, slot: i };
  });
}

/** The list when every member is an integer in `[0, limit)` (`limit` is exclusive; a count may be any size); else undefined. */
function withinRange(
  list: readonly (number | undefined)[] | undefined,
  limit: number,
): number[] | undefined {
  if (list === undefined) return undefined;
  const out: number[] = [];
  for (const n of list) {
    if (n === undefined || n < 0 || n >= limit) return undefined;
    out.push(n);
  }
  return out;
}

const named = (
  slots: readonly (ArtifactRefDraft | undefined)[],
): ArtifactRefDraft[] => slots.flatMap((r) => (r === undefined ? [] : [r]));

/** Reads the inputs, outputs and derivation of a generic step span. */
export function readStepIO(a: Attributes): StepIO {
  const ignored: string[] = [];
  const inputs = readSide(a, INPUT_KEYS, ignored);
  const outputs = readSide(a, OUTPUT_KEYS, ignored);
  const counts = intList(a, STEP_OUTPUT_DERIVED_COUNTS);
  const from = intList(a, STEP_OUTPUT_DERIVED_FROM);
  const io: StepIO = {
    inputs: named(inputs),
    outputs: named(outputs),
    derivation: "all",
    pairs: [],
    ignored,
  };
  if (counts === undefined && from === undefined) return io;
  const sizes = withinRange(counts, Infinity);
  const sources = withinRange(from, inputs.length);
  const total = sizes?.reduce((x, y) => x + y, 0);
  if (
    sizes === undefined ||
    sources === undefined ||
    sizes.length !== outputs.length ||
    total !== sources.length
  ) {
    ignored.push(STEP_OUTPUT_DERIVED_COUNTS, STEP_OUTPUT_DERIVED_FROM);
    return io;
  }
  let next = 0;
  sizes.forEach((count, i) => {
    const output = outputs[i];
    for (const index of sources.slice(next, next + count)) {
      const input = inputs[index];
      if (input !== undefined && output !== undefined) {
        io.pairs.push({ input, output });
      }
    }
    next += count;
  });
  if (io.pairs.length > 0) io.derivation = "explicit";
  return io;
}
