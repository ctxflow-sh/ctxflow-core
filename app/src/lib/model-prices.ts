/** Model prices of a project: the providers by name, the day a price starts and where the prices are managed. */
import type { ModelpricesListModelPriceBody as ListPrice } from "@/generated/api/types.gen";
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

/** Said where there is no list of prices; true whether the server renews the list or not. */
export const NO_LIST_YET = "ctxflow has no list prices yet.";

/** A call has no cost because no price applies to it: a price of the project can give it one. */
export function lacksPrice(reason: string | null | undefined): boolean {
  return reason === "no_price" || reason === "price_list_unavailable";
}

/**
 * What the list is asked for a search: it matches the ids of the providers, and the screen shows their names. A text
 * that begins a word of a name, and is in none of the ids it names, is asked as what those ids begin with.
 */
export function listSearch(text: string): string {
  const typed = text.trim();
  const wanted = typed.toLowerCase();
  const ids = Object.entries(PROVIDER_LABELS)
    .filter(([, label]) => ` ${label.toLowerCase()}`.includes(` ${wanted}`))
    .map(([id]) => id);
  const [first] = ids;
  if (first === undefined || ids.some((id) => id.includes(wanted)))
    return typed;
  let shared = first;
  while (!ids.every((id) => id.startsWith(shared)))
    shared = shared.slice(0, -1);
  return shared || typed;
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

/** A price that starts later than now does not price any call yet. */
export function startsLater(validFrom: string | null): boolean {
  return validFrom !== null && Date.parse(validFrom) > Date.now();
}

/** What the form of a new price starts with; the rest is left empty. */
export type PriceStart = Pick<ShownPrice, "model"> &
  Partial<Omit<ShownPrice, "model">> & {
    /** The list has a higher price for long context, which an own price does not have. */
    tiered?: boolean;
  };

/** A price of one's own that begins as a price of the list: its base prices, and its day when it is still to come. */
export function startFromList(price: ListPrice): PriceStart {
  const { tiers, validFrom, ...base } = price;
  return {
    ...base,
    validFrom: startsLater(validFrom) ? validFrom : null,
    tiered: tiers.length > 0,
  };
}

/** A new price a turn asks for. */
export interface PriceRequest {
  model: string;
  /** The provider of the calls. */
  provider?: string | null;
  /** The price of the list that priced them, to start from. */
  list?: { provider: string; validFrom: string | null };
}

/** What the settings page opens with when it is reached from a turn. */
export type ModelPricesIntent = { add: PriceRequest } | { edit: string };

function intentQuery(intent: ModelPricesIntent): Record<string, string> {
  if ("edit" in intent) return { edit: intent.edit };
  const { model, provider, list } = intent.add;
  const query: Record<string, string> = { add: model };
  if (provider) query["provider"] = provider;
  if (list) query["list"] = list.provider;
  if (list?.validFrom) query["listFrom"] = list.validFrom;
  return query;
}

/** The new price the address asks for, if any, and the parameters that are not about it. */
export function readPriceRequest<T>(query: Readonly<Record<string, T>>): {
  request: PriceRequest | null;
  rest: Record<string, T>;
} {
  const text = (name: string): string | null => {
    const value = query[name];
    return typeof value === "string" ? value : null;
  };
  const taken = new Set(["add", "provider", "list", "listFrom"]);
  const rest = Object.fromEntries(
    Object.entries(query).filter(([name]) => !taken.has(name)),
  );
  const model = text("add");
  if (model === null) return { request: null, rest };
  const request: PriceRequest = { model, provider: text("provider") };
  const list = text("list");
  if (list !== null)
    request.list = { provider: list, validFrom: text("listFrom") };
  return { request, rest };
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
