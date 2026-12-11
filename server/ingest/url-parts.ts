/**
 * URL parts derived by the core (ADR-016): the ingest takes the full URL off the span (it is
 * content, it may carry a query or credentials), so the parts that are safe to show are made here,
 * before, and kept as standard attributes. Never the query, the fragment or the userinfo.
 */
import { safeTarget } from "../../shared/operation-access";
import { DERIVED_URL_SOURCE_KEY } from "../trace/values";
import { addIgnored, type IgnoredTally } from "./ignored";
import type { KeyValue } from "./otlp-schema";

/** The safe parts of an absolute URL. `port` is only the explicit one. */
interface UrlParts {
  scheme: string;
  host: string;
  port?: number;
  path: string;
}

/** Parts of an absolute URL with a host; undefined for anything else (relative, malformed, no host). */
function parseUrlParts(text: string): UrlParts | undefined {
  let url: URL;
  try {
    url = new URL(text.trim());
  } catch {
    return undefined;
  }
  // WHATWG keeps the brackets of an IPv6 host; `server.address` does not.
  const host = url.hostname.replace(/^\[|\]$/g, "");
  if (host === "") return undefined;
  return {
    scheme: url.protocol.replace(/:$/, ""),
    host,
    ...(url.port === "" ? {} : { port: Number(url.port) }),
    path: url.pathname === "" ? "/" : url.pathname,
  };
}

/** Content attributes the parts are taken from, in order of precedence (the stable key wins). */
const URL_SOURCE_KEYS = ["url.full", "http.url"] as const;

/** Old keys that stand for a new one: sending the old one counts as sending the new one. */
const OLD_TO_NEW: Readonly<Record<string, string>> = {
  "net.peer.name": "server.address",
  "net.peer.port": "server.port",
  "http.scheme": "url.scheme",
};

function stringOf(list: readonly KeyValue[], key: string): string | undefined {
  return list.find((a) => a.key === key)?.value?.stringValue;
}

/**
 * The derived URL attributes of a span: from `url.full` (else `http.url`) among its `content`
 * attributes, the parts the producer did not send among its `kept` ones. Nothing when the URL is
 * missing or invalid. A producer value is never overwritten.
 */
export function derivedUrlParts(
  content: readonly KeyValue[],
  kept: readonly KeyValue[],
): KeyValue[] {
  // The first source that parses: an invalid `url.full` does not hide a good `http.url`.
  const found = URL_SOURCE_KEYS.flatMap((key) => {
    const parts = parseUrlParts(stringOf(content, key) ?? "");
    return parts === undefined ? [] : [{ source: key, parts }];
  })[0];
  if (found === undefined) return [];
  const { source, parts } = found;
  // A producer value wins, under the new key or the old one.
  const sent = new Set(kept.map((a) => OLD_TO_NEW[a.key] ?? a.key));
  const candidates: KeyValue[] = [
    { key: "url.scheme", value: { stringValue: parts.scheme } },
    { key: "server.address", value: { stringValue: parts.host } },
    ...(parts.port === undefined
      ? []
      : [{ key: "server.port", value: { intValue: String(parts.port) } }]),
    { key: "url.path", value: { stringValue: parts.path } },
  ];
  const added = candidates.filter((a) => !sent.has(a.key));
  if (added.length === 0) return [];
  return [
    ...added,
    { key: DERIVED_URL_SOURCE_KEY, value: { stringValue: source } },
  ];
}

/** Attributes that hold a whole URL or a request target: userinfo, query and fragment go. */
const URL_VALUE_KEYS: ReadonlySet<string> = new Set([
  "url.full",
  "url.original",
  "http.url",
  "http.target",
  "url.path",
]);

/** Attributes that are only a query string: nothing of them is kept. */
const URL_QUERY_KEYS: ReadonlySet<string> = new Set(["url.query"]);

/** Attributes that hold a host: a `user:pass@` prefix goes. */
const URL_HOST_KEYS: ReadonlySet<string> = new Set([
  "server.address",
  "net.peer.name",
  "url.domain",
]);

/** Attributes that hold a fragment: dropped, like the query. */
const URL_FRAGMENT_KEYS: ReadonlySet<string> = new Set(["url.fragment"]);

/** The single rule for URL values: userinfo, query and fragment go, the path stays. */
function redactUrl(value: string): string {
  return safeTarget(value);
}

/**
 * The attribute with its URL secrets removed, or undefined when nothing of it may be kept: a bare
 * query string or fragment, or a value of a URL key that is not a string (counted in `tally`).
 * Other keys pass through unchanged. Applied at ingest, before the attribute reaches the ledger
 * or the text store.
 */
function redactUrlAttribute(
  attribute: KeyValue,
  tally: IgnoredTally,
): KeyValue | undefined {
  const { key, value } = attribute;
  if (URL_QUERY_KEYS.has(key) || URL_FRAGMENT_KEYS.has(key)) return undefined;
  const isValue = URL_VALUE_KEYS.has(key);
  if (!isValue && !URL_HOST_KEYS.has(key)) return attribute;
  const text = value?.stringValue;
  if (text === undefined) {
    addIgnored(tally, "over_limit", key);
    return undefined;
  }
  const safe = redactUrl(text);
  return {
    key,
    value: {
      stringValue: isValue ? safe : safe.slice(safe.lastIndexOf("@") + 1),
    },
  };
}

/** {@link redactUrlAttribute} over a list. */
export function redactUrlAttributes(
  list: readonly KeyValue[],
  tally: IgnoredTally,
): KeyValue[] {
  return list.flatMap((a) => {
    const redacted = redactUrlAttribute(a, tally);
    return redacted === undefined ? [] : [redacted];
  });
}
