import { ATTRIBUTE_LIMITS } from "../../shared/capabilities";
import validateAttributeName from "../semconv/attribute-names.validator.generated.mjs";
import { addIgnored, type IgnoredTally } from "./ignored";
import type { AnyValue, KeyValue } from "./otlp-schema";

/**
 * Flexible spec (ADR-015): an attribute the core does not know or that is over a limit is left out
 * and counted, never a reason to refuse the request. Limits follow the OTel SDK defaults where
 * there is one (128 attributes per span, event and link); the body size cap stays a 413.
 */

/** Most attributes kept per list (span, event, link, resource, scope); the rest are left out. */
export const MAX_ATTRIBUTES_PER_LIST = ATTRIBUTE_LIMITS.perList;
/** Longest attribute key kept. */
export const MAX_KEY_LENGTH = ATTRIBUTE_LIMITS.keyChars;
/**
 * Longest string (or base64 of bytes) of a value the ledger keeps, at any depth. Content stored as
 * text («Store text») has its own caps (`text.ts`).
 */
export const MAX_VALUE_CHARS = ATTRIBUTE_LIMITS.valueChars;
/**
 * Most items of an array (or entries of a key-value list) at any depth of a value the ledger
 * keeps. High on purpose: an ingestion span lists the ids and hashes of every chunk it wrote.
 */
export const MAX_ARRAY_ITEMS = ATTRIBUTE_LIMITS.listItems;

/** A list with the attributes left out taken off, and how many were. */
export interface Trimmed {
  kept: KeyValue[];
  dropped: number;
}

/** True when `key` is a `ctxflow.*` key the semantic conventions of this core do not declare. */
export function isUnknownKey(key: string): boolean {
  return !validateAttributeName(key);
}

/**
 * Leaves out, before any other check, the unknown `ctxflow.*` keys, the keys longer than
 * {@link MAX_KEY_LENGTH} and the attributes past {@link MAX_ATTRIBUTES_PER_LIST}, in that order.
 * What is left out is never checked nor stored, so it cannot reject the request or keep content.
 */
export function trimKeys(
  list: readonly KeyValue[],
  tally: IgnoredTally,
): Trimmed {
  const kept: KeyValue[] = [];
  for (const attribute of list) {
    if (isUnknownKey(attribute.key)) {
      addIgnored(tally, "unknown_key", attribute.key);
    } else if (attribute.key.length > MAX_KEY_LENGTH) {
      addIgnored(tally, "over_limit", attribute.key);
    } else if (kept.length >= MAX_ATTRIBUTES_PER_LIST) {
      addIgnored(tally, "over_limit", attribute.key);
    } else {
      kept.push(attribute);
    }
  }
  return { kept, dropped: list.length - kept.length };
}

/** True when no string of `value` is over {@link MAX_VALUE_CHARS} and no list over {@link MAX_ARRAY_ITEMS}. */
function fits(value: AnyValue | undefined): boolean {
  if (value === undefined) return true;
  if (value.stringValue !== undefined)
    return value.stringValue.length <= MAX_VALUE_CHARS;
  if (value.bytesValue !== undefined) {
    const chars =
      typeof value.bytesValue === "string"
        ? value.bytesValue.length
        : Math.ceil(value.bytesValue.length / 3) * 4;
    return chars <= MAX_VALUE_CHARS;
  }
  const items = value.arrayValue?.values ?? [];
  const entries = value.kvlistValue?.values ?? [];
  if (items.length > MAX_ARRAY_ITEMS || entries.length > MAX_ARRAY_ITEMS)
    return false;
  return (
    items.every(fits) &&
    entries.every((e) => e.key.length <= MAX_KEY_LENGTH && fits(e.value))
  );
}

/**
 * Leaves out the attributes whose value is over {@link MAX_VALUE_CHARS} or {@link MAX_ARRAY_ITEMS}.
 * Runs on what the ledger keeps, after the custody guard and the text split, so content is never
 * dropped here when it would have been refused or stored as text.
 */
export function trimValues(
  list: readonly KeyValue[],
  tally: IgnoredTally,
): Trimmed {
  const kept = list.filter((attribute) => {
    if (fits(attribute.value)) return true;
    addIgnored(tally, "over_limit", attribute.key);
    return false;
  });
  return { kept, dropped: list.length - kept.length };
}
