import { slugify } from "#shared/slug";
import type { PublicIssue } from "./infra/issues";

/** The slug of `name` for a field called `field`; a VALIDATION error when nothing usable is left. */
export function slugOf(
  errors: {
    VALIDATION: (options: {
      message?: string;
      data: { issues: PublicIssue[] };
    }) => Error;
  },
  name: string,
  field = "name",
): string {
  const slug = slugify(name);
  if (slug === "")
    throw errors.VALIDATION({
      message: "Invalid name",
      data: { issues: [{ path: [field], message: "Invalid name" }] },
    });
  return slug;
}
