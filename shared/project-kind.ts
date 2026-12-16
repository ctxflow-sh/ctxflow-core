/** Kinds of project: `demo` is the sample project of the demo agent (one per organization). */
export const PROJECT_KINDS = ["standard", "demo"] as const;
export type ProjectKind = (typeof PROJECT_KINDS)[number];
