import { type SQL, sql } from "drizzle-orm";

/** Row comparison `(a, b) < (x, y)` (`>` for `asc`): the rows after a keyset position when all columns sort alike. */
export function keysetAfter(
  columns: SQL[],
  values: SQL[],
  direction: "asc" | "desc",
): SQL {
  if (columns.length === 0 || columns.length !== values.length) {
    throw new Error(
      "keysetAfter: columns and values must be the same non-empty length",
    );
  }
  const op = direction === "asc" ? sql`>` : sql`<`;
  const comma = sql`, `;
  return sql`(${sql.join(columns, comma)}) ${op} (${sql.join(values, comma)})`;
}
