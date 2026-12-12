import postgres from "postgres";
import { afterAll, beforeAll, expect, inject, it } from "vitest";
import { endUserKeys } from "../../server/semconv/dialects";

let admin: postgres.Sql;

beforeAll(() => {
  admin = postgres(inject("adminUrl"));
});

afterAll(async () => {
  await admin.end();
});

it("lists in ctxflow_trace_names_user the same end-user keys the core reads", async () => {
  const [row] = await admin<{ def: string }[]>`
    select pg_get_functiondef('public.ctxflow_trace_names_user(text,text,text,text,text)'::regprocedure) as def`;
  const array = /ARRAY\[([^\]]*)\]/.exec(row?.def ?? "")?.[1] ?? "";
  const sqlKeys = [...array.matchAll(/'([^']+)'/g)].map((m) => m[1]).sort();
  expect(sqlKeys).toEqual([...endUserKeys()].sort());
});
