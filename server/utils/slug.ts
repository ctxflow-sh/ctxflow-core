import { slugify } from "#shared/slug";
import { validation } from "../errors";

/** The slug of `name`; a VALIDATION error on the `name` field when nothing usable is left. */
export function slugOrThrow(name: string): string {
  const slug = slugify(name);
  if (slug === "") {
    throw validation(
      [{ path: ["name"], message: "Invalid name" }],
      "Invalid name",
    );
  }
  return slug;
}
