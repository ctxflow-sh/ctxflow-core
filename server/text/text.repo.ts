/**
 * All I/O of the stored text (`span_text`): the «Store text» switch of a project, the rows of an
 * append, and the expiry of the text past the retention of its project (`project.text_retention_days`).
 * The sweep reads the organizations (not under RLS) and works one organization at a time, in
 * transactions the service opens.
 */
import { and, eq, inArray, lt, sql } from "drizzle-orm";
import { organization, project, spanText } from "../db/schema";
import type { LedgerContext } from "../ledger";
import { useDb } from "../utils/db";
import { dbOf, type TenantTx, type Tx } from "../utils/tenant";
import type { SpanTextRow } from "./text.rules";

/** «Store text» of the project of `chain` (false when the project is gone). */
export async function storesText(
  uow: Tx,
  chain: Pick<LedgerContext, "tenantId" | "projectId">,
): Promise<boolean> {
  const [row] = await dbOf(uow)
    .select({ storeText: project.storeText })
    .from(project)
    .where(
      and(
        eq(project.tenantId, chain.tenantId),
        eq(project.id, chain.projectId),
      ),
    );
  return row?.storeText === true;
}

/**
 * «Store text» read `FOR SHARE` inside the append transaction: a PATCH that switches it off waits
 * for the appends in flight, and an append that comes after it sees off and stores nothing.
 */
export async function lockStoresText(
  tx: TenantTx,
  chain: LedgerContext,
): Promise<boolean> {
  const [policy] = await tx
    .select({ storeText: project.storeText })
    .from(project)
    .where(
      and(
        eq(project.tenantId, chain.tenantId),
        eq(project.id, chain.projectId),
      ),
    )
    .for("share");
  return policy?.storeText === true;
}

/** Rows per INSERT statement (12 columns each, far below the parameter limit). */
const INSERT_BATCH = 500;

/** Inserts the rows, queued together on the transaction's connection: one round trip for the lot. */
export async function insertTexts(
  tx: TenantTx,
  rows: readonly SpanTextRow[],
): Promise<void> {
  const writes: PromiseLike<unknown>[] = [];
  for (let i = 0; i < rows.length; i += INSERT_BATCH) {
    writes.push(tx.insert(spanText).values(rows.slice(i, i + INSERT_BATCH)));
  }
  await Promise.all(writes);
}

/** A project and its retention. */
export interface Retention {
  id: string;
  days: number;
}

/** The text of `p` past its retention (live rows only: the partial index `span_text_live_idx`). */
function due(tenantId: string, p: Retention) {
  return and(
    eq(spanText.tenantId, tenantId),
    eq(spanText.projectId, p.id),
    sql`${spanText.value} is not null`,
    lt(spanText.receivedAt, sql`now() - make_interval(days => ${p.days})`),
  );
}

/** Sets `app.project_id` for the RLS of `span_text` (transaction-local). */
export function inProject(tx: TenantTx, projectId: string) {
  return tx.execute(
    sql`select set_config('app.project_id', ${projectId}, true)`,
  );
}

/** Projects of the organization with text past their retention (one probe each, pipelined). */
export async function dueProjects(
  uow: Tx,
  tenantId: string,
): Promise<Retention[]> {
  const tx = dbOf(uow);
  const projects = await tx
    .select({ id: project.id, days: project.textRetentionDays })
    .from(project)
    .where(eq(project.tenantId, tenantId));
  // Queued together (one round trip): each probe runs right after its own `set_config`.
  const probes = projects.map((p) =>
    Promise.all([
      inProject(tx, p.id),
      tx
        .select({ id: spanText.id })
        .from(spanText)
        .where(due(tenantId, p))
        .limit(1),
    ]),
  );
  const found = await Promise.all(probes);
  return projects.filter((_, i) => (found[i]?.[1].length ?? 0) > 0);
}

/** Expires one batch of the project's due text; returns how many rows. */
export async function expireBatch(
  uow: Tx,
  tenantId: string,
  p: Retention,
  limit: number,
): Promise<number> {
  const tx = dbOf(uow);
  const rows = await tx
    .update(spanText)
    .set({ value: null, expiredAt: sql`now()` })
    .where(
      and(
        eq(spanText.tenantId, tenantId),
        eq(spanText.projectId, p.id),
        inArray(
          spanText.id,
          tx
            .select({ id: spanText.id })
            .from(spanText)
            .where(due(tenantId, p))
            .limit(limit),
        ),
      ),
    )
    .returning({ id: spanText.id });
  return rows.length;
}

/** Ids of every organization (not under RLS), by id. */
export async function listTenantIds(): Promise<string[]> {
  const tenants = await useDb()
    .select({ id: organization.id })
    .from(organization)
    .orderBy(organization.id);
  return tenants.map((t) => t.id);
}
