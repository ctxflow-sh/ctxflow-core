/** Model prices of a project: the providers by name, the day a price starts and where the prices are managed. */
import { MODEL_PRICES_SETTINGS_NAV, projectPath } from "@/lib/nav";

/** Names of the providers as `gen_ai.provider.name` writes them. */
const PROVIDER_LABELS: Readonly<Record<string, string>> = {
  anthropic: "Anthropic",
  "aws.bedrock": "AWS Bedrock",
  "azure.ai.inference": "Azure AI Inference",
  "azure.ai.openai": "Azure OpenAI",
  cohere: "Cohere",
  deepseek: "DeepSeek",
  "gcp.gemini": "Google Gemini",
  "gcp.vertex_ai": "Google Vertex AI",
  groq: "Groq",
  mistral_ai: "Mistral AI",
  openai: "OpenAI",
  perplexity: "Perplexity",
  x_ai: "xAI",
};

/** Said where there is no list of prices. */
export const NO_LIST_YET =
  "ctxflow could not download the list prices yet. It tries again on its own.";

/** A call has no cost because no price applies to it: a price of the project can give it one. */
export function lacksPrice(reason: string | null | undefined): boolean {
  return reason === "no_price" || reason === "price_list_unavailable";
}

/** The providers a price can be limited to from the form. */
export const PRICE_PROVIDERS: readonly string[] = Object.keys(PROVIDER_LABELS);

/** The name of a provider; one without a name is shown as it is. */
export function providerLabel(provider: string): string {
  return PROVIDER_LABELS[provider] ?? provider;
}

const DAY = new Intl.DateTimeFormat("en-GB", {
  day: "numeric",
  month: "short",
  year: "numeric",
  timeZone: "UTC",
});

/** `1 Dec 2026`: a price starts at 00:00 UTC of a day, and is that day in every time zone. */
export function priceDay(validFrom: string): string {
  return DAY.format(new Date(validFrom));
}

const FIRST_DAY = "2020-01-01";
const YEARS_AHEAD = 10;

/**
 * Why a day written in the date field cannot start a price; empty for a good one. It catches a year typed half way
 * (`0026`), which would price all past calls, and one of more than four digits.
 */
export function startDayProblem(day: string, today = new Date()): string {
  const last = new Date(today);
  last.setUTCFullYear(last.getUTCFullYear() + YEARS_AHEAD);
  const lastDay = last.toISOString().slice(0, 10);
  const inRange =
    /^\d{4}-\d{2}-\d{2}$/.test(day) && day >= FIRST_DAY && day <= lastDay;
  return day === "" || inRange
    ? ""
    : `Enter a date from ${priceDay(FIRST_DAY)} to ${priceDay(lastDay)}.`;
}

/** A price as the tables show it: one of the project, or one of the list. */
export interface ShownPrice {
  model: string;
  provider: string | null;
  validFrom: string | null;
  inputUsd: string;
  outputUsd: string;
  cacheReadUsd: string | null;
  cacheWriteUsd: string | null;
}

/** Names a price for its buttons: a model can have several. */
export function priceName({ model, provider, validFrom }: ShownPrice): string {
  const of = provider === null ? "" : `, ${providerLabel(provider)}`;
  const since = validFrom === null ? "" : `, from ${priceDay(validFrom)}`;
  return `${model}${of}${since}`;
}

/** What the form of a new price starts with; the rest is left empty. */
export type PriceStart = Pick<ShownPrice, "model"> &
  Partial<Omit<ShownPrice, "model" | "validFrom">>;

/** What the settings page opens with when it is reached from a turn. */
export type ModelPricesIntent = { add: PriceStart } | { edit: string };

/** The fields of a start besides the model, by their name in the address. */
const START_QUERY = {
  provider: "provider",
  input: "inputUsd",
  output: "outputUsd",
  cacheRead: "cacheReadUsd",
  cacheWrite: "cacheWriteUsd",
} as const;

function intentQuery(intent: ModelPricesIntent): Record<string, string> {
  if ("edit" in intent) return { edit: intent.edit };
  const query: Record<string, string> = { add: intent.add.model };
  for (const [name, field] of Object.entries(START_QUERY)) {
    const value = intent.add[field];
    if (value) query[name] = value;
  }
  return query;
}

/** The start the address asks for, if any, and the parameters that are not about it. */
export function readPriceStart<T>(query: Readonly<Record<string, T>>): {
  start: PriceStart | null;
  rest: Record<string, T>;
} {
  const start: PriceStart = { model: "" };
  for (const [name, field] of Object.entries(START_QUERY)) {
    const value = query[name];
    if (typeof value === "string") start[field] = value;
  }
  const taken = new Set(["add", ...Object.keys(START_QUERY)]);
  const rest = Object.fromEntries(
    Object.entries(query).filter(([name]) => !taken.has(name)),
  );
  const model = query["add"];
  if (typeof model !== "string") return { start: null, rest };
  return { start: { ...start, model }, rest };
}

/** The settings page, opened on a form, with the way back to the page it is left from. */
export function modelPricesLink(
  projectId: string,
  intent: ModelPricesIntent,
  back: string,
): { path: string; query: Record<string, string> } {
  return {
    path: projectPath(projectId, MODEL_PRICES_SETTINGS_NAV.segment),
    query: { ...intentQuery(intent), back },
  };
}
