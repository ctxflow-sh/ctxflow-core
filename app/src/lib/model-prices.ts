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

/** What the settings page opens with when it is reached from a turn. */
export type ModelPricesIntent = { add: string } | { edit: string };

/** The settings page, opened on a form, with the way back to the page it is left from. */
export function modelPricesLink(
  projectId: string,
  intent: ModelPricesIntent,
  back: string,
): { path: string; query: Record<string, string> } {
  return {
    path: projectPath(projectId, MODEL_PRICES_SETTINGS_NAV.segment),
    query: { ...intent, back },
  };
}
