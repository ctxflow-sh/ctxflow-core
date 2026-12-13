/** Anything a validator reports for one invalid field: a Standard Schema issue or a zod issue. */
interface RawIssue {
  message: string;
  path?: readonly (PropertyKey | { key: PropertyKey })[] | undefined;
}

/** One issue as it travels in the `data.issues` of a VALIDATION error (see `validationIssueSchema`). */
export interface PublicIssue {
  path: (string | number)[];
  message: string;
}

function segment(part: PropertyKey | { key: PropertyKey }): string | number {
  const key = typeof part === "object" ? part.key : part;
  return typeof key === "symbol" ? key.toString() : key;
}

/** The issues of a failed validation in the public form: the path as plain segments, the message. */
export function toPublicIssues(issues: readonly RawIssue[]): PublicIssue[] {
  return issues.map((issue) => ({
    path: (issue.path ?? []).map(segment),
    message: issue.message,
  }));
}

/** True for a value shaped like a list of issues (what zod puts in `issues`). */
export function isIssueList(value: unknown): value is RawIssue[] {
  return (
    Array.isArray(value) &&
    value.length > 0 &&
    value.every(
      (item) =>
        typeof item === "object" &&
        item !== null &&
        "message" in item &&
        typeof item.message === "string",
    )
  );
}
