import { rangeText } from "@/lib/range";
import { SCORE_SOURCES, type ScoreSource } from "@/lib/scores";
import type {
  EvalsFieldBody,
  EvalsScoreFieldSummaryBody as SourceSummary,
} from "@/generated/api/types.gen";

/** The scores of one field in the window: one entry per source, never averaged together. */
export interface FieldOverview {
  id: string;
  name: string;
  valueType: SourceSummary["valueType"];
  archived: boolean;
  /** About whole conversations, not about answers. */
  ofConversations: boolean;
  /** Current scores of every source. */
  count: number;
  sources: SourceSummary[];
}

/** The fields with scores, in the order of the project's fields; sources in the order of the legend. */
export function overviewOf(
  items: readonly SourceSummary[],
  fields: readonly EvalsFieldBody[],
): FieldOverview[] {
  const byId = new Map<string, FieldOverview>();
  const order = (source: ScoreSource): number => SCORE_SOURCES.indexOf(source);
  for (const item of items) {
    const row = byId.get(item.fieldId) ?? {
      id: item.fieldId,
      name: item.field,
      valueType: item.valueType,
      archived: item.archived,
      ofConversations:
        fields.find((f) => f.id === item.fieldId)?.appliesTo === "conversation",
      count: 0,
      sources: [],
    };
    row.count += item.count;
    row.sources.push(item);
    byId.set(item.fieldId, row);
  }
  for (const row of byId.values())
    row.sources.sort((a, b) => order(a.source) - order(b.source));
  const position = new Map(fields.map((f, i) => [f.id, i]));
  return [...byId.values()].sort(
    (a, b) =>
      (position.get(a.id) ?? fields.length) -
        (position.get(b.id) ?? fields.length) || a.name.localeCompare(b.name),
  );
}

/** An average as text: the share of likes of a like field, else the 0 to 1 mean. */
export function averageText(
  valueType: SourceSummary["valueType"],
  average: number,
): string {
  return valueType === "like"
    ? `${Math.round(average * 100)}% like`
    : average.toFixed(2);
}

/** The daily series of one source in words, for who cannot see the line. */
export function seriesText(item: SourceSummary): string {
  const days = item.days.flatMap((d) =>
    d.average === null
      ? []
      : [
          `${rangeText(d.day, d.day)} ${averageText(item.valueType, d.average)}`,
        ],
  );
  return `By day (UTC): ${days.join(", ")}`;
}
