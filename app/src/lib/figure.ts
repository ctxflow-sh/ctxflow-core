import type { AnalyticsFigureBodyInt as Shape } from "@/generated/api/types.gen";

/** The member of the generated figure with this `status`. */
type Of<S extends Shape["status"]> = Extract<Shape, { status: S }>;

/**
 * A figure of the API whose value is a `T`: the three shapes of the generated figure (`status` says whether the
 * value and the reason are set), whatever the value type.
 */
export type Figure<T> =
  | (Omit<Of<"available">, "value"> & { value: T })
  | (Omit<Of<"partial">, "value"> & { value: T })
  | Of<"unavailable">;
