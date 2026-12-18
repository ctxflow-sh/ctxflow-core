import {
  and,
  asc,
  eq,
  getTableColumns,
  gt,
  inArray,
  lte,
  max,
  sql,
} from "drizzle-orm";
import {
  endUserErasure,
  endUserErasureTrace,
  environment,
  evidenceEvent,
  project,
  spanText,
} from "../db/schema";
import { receivedAtOrAfterEnvironmentFloor } from "../db/ledger-floor";
import { dbOf, type Tx } from "../utils/tenant";

/** The tenant and project an export reads. */
export interface ExportScope {
  tenantId: string;
  projectId: string;
}

export type EvidenceEventRow = typeof evidenceEvent.$inferSelect;
export type SpanTextRow = typeof spanText.$inferSelect;

/** A project and its environments as the export manifest names them. */
export interface ExportProject {
  id: string;
  name: string;
  slug: string;
}

/** The project of the tenant (id, name, slug), or undefined. */
export async function findProject(
  uow: Tx,
  tenantId: string,
  projectId: string,
): Promise<ExportProject | undefined> {
  const [found] = await dbOf(uow)
    .select({ id: project.id, name: project.name, slug: project.slug })
    .from(project)
    .where(and(eq(project.tenantId, tenantId), eq(project.id, projectId)));
  return found;
}

/** The environments of a project, oldest first. */
export function listEnvironments(
  uow: Tx,
  tenantId: string,
  projectId: string,
): Promise<{ id: string; name: string }[]> {
  return dbOf(uow)
    .select({ id: environment.id, name: environment.name })
    .from(environment)
    .where(
      and(
        eq(environment.tenantId, tenantId),
        eq(environment.projectId, projectId),
      ),
    )
    .orderBy(asc(environment.createdAt), asc(environment.id));
}

/** The highest ledger `seq` of each environment of a project (an environment with no events is absent). */
export async function maxSeqByEnvironment(
  uow: Tx,
  tenantId: string,
  projectId: string,
): Promise<Map<string, number>> {
  const maxima = await dbOf(uow)
    .select({
      environmentId: evidenceEvent.environmentId,
      seq: max(evidenceEvent.seq),
    })
    .from(evidenceEvent)
    .where(
      and(
        eq(evidenceEvent.tenantId, tenantId),
        eq(evidenceEvent.projectId, projectId),
      ),
    )
    .groupBy(evidenceEvent.environmentId);
  return new Map(maxima.map((m) => [m.environmentId, m.seq ?? 0]));
}

/**
 * The traces of a pending end-user erasure among `traceIds` (hidden, not yet erased), with the
 * time of the request.
 */
export async function hiddenTraces(
  uow: Tx,
  tenantId: string,
  projectId: string,
  environmentId: string,
  traceIds: readonly string[],
): Promise<Map<string, Date>> {
  const rows = await dbOf(uow)
    .select({
      traceId: endUserErasureTrace.traceId,
      requestedAt: endUserErasure.requestedAt,
    })
    .from(endUserErasureTrace)
    .innerJoin(
      endUserErasure,
      eq(endUserErasure.id, endUserErasureTrace.erasureId),
    )
    .where(
      and(
        eq(endUserErasureTrace.tenantId, tenantId),
        eq(endUserErasureTrace.projectId, projectId),
        eq(endUserErasureTrace.environmentId, environmentId),
        inArray(endUserErasureTrace.traceId, [...traceIds]),
      ),
    );
  return new Map(rows.map((r) => [r.traceId, r.requestedAt]));
}

/** The next `limit` ledger rows of an environment after `after`, up to `cutSeq`, by `seq`. */
export function eventsAfter(
  uow: Tx,
  scope: ExportScope,
  environmentId: string,
  after: number,
  cutSeq: number,
  limit: number,
): Promise<EvidenceEventRow[]> {
  return dbOf(uow)
    .select()
    .from(evidenceEvent)
    .where(
      and(
        eq(evidenceEvent.tenantId, scope.tenantId),
        eq(evidenceEvent.projectId, scope.projectId),
        eq(evidenceEvent.environmentId, environmentId),
        gt(evidenceEvent.seq, after),
        lte(evidenceEvent.seq, cutSeq),
        receivedAtOrAfterEnvironmentFloor(evidenceEvent.receivedAt, {
          tenantId: scope.tenantId,
          environmentId,
        }),
      ),
    )
    .orderBy(asc(evidenceEvent.seq))
    .limit(limit);
}

/**
 * The next `limit` `span_text` rows of an environment after row id `after`, up to ledger `cutSeq`, by id.
 * A value past the retention of the project (the sweep's rule, by the database clock) comes out as null
 * with `expiredAt` set, before the sweep has run; the rows are narrowed by the same index as before.
 */
export function textAfter(
  uow: Tx,
  scope: ExportScope,
  environmentId: string,
  after: number,
  cutSeq: number,
  limit: number,
): Promise<SpanTextRow[]> {
  const expiring = sql`${spanText.value} is not null and ${spanText.receivedAt} < now() - make_interval(days => (
    select ${project.textRetentionDays} from ${project}
    where ${project.tenantId} = ${scope.tenantId} and ${project.id} = ${scope.projectId}))`;
  return dbOf(uow)
    .select({
      ...getTableColumns(spanText),
      value: sql<
        string | null
      >`case when ${expiring} then null else ${spanText.value} end`,
      expiredAt:
        sql<Date | null>`case when ${expiring} then now() else ${spanText.expiredAt} end`.mapWith(
          spanText.expiredAt,
        ),
    })
    .from(spanText)
    .where(
      and(
        eq(spanText.tenantId, scope.tenantId),
        eq(spanText.projectId, scope.projectId),
        eq(spanText.environmentId, environmentId),
        gt(spanText.id, after),
        lte(spanText.seq, cutSeq),
        receivedAtOrAfterEnvironmentFloor(spanText.receivedAt, {
          tenantId: scope.tenantId,
          environmentId,
        }),
      ),
    )
    .orderBy(asc(spanText.id))
    .limit(limit);
}
