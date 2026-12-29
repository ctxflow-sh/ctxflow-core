/** Model connections: the people-facing names of the providers and of the failures of a connection test. */
import type {
  LlmconnectionsConnectionBody,
  LlmconnectionsTestBody,
} from "@/generated/api/types.gen";

export type ModelProvider = LlmconnectionsConnectionBody["provider"];

export const MODEL_PROVIDERS: readonly ModelProvider[] = [
  "openai",
  "anthropic",
  "openai_compatible",
  "anthropic_compatible",
];

export const MODEL_PROVIDER_LABELS: Record<ModelProvider, string> = {
  openai: "OpenAI",
  anthropic: "Anthropic",
  openai_compatible: "OpenAI compatible",
  anthropic_compatible: "Anthropic compatible",
};

/** A server that the person names: it has a base URL of its own and may ask for no key. */
export function isCompatible(provider: ModelProvider): boolean {
  return (
    provider === "openai_compatible" || provider === "anthropic_compatible"
  );
}

/** First part of the query key of the models that a connection lists. */
export const CONNECTION_MODELS_KEY = "llm-connection-models";

type TestFailure = NonNullable<LlmconnectionsTestBody["failure"]>;

const TEST_FAILURES: Record<TestFailure, string> = {
  needs_new_key: "The stored key cannot be opened any more. Replace the key.",
  key_rejected: "The provider rejected the key.",
  rate_limited: "The provider is limiting requests. Try again later.",
  timeout: "The provider did not answer in time.",
  refused_address: "The server does not allow this address.",
  unavailable: "The provider is not available. Check the base URL.",
  rejected: "The provider rejected the request.",
};

/** The result of a test as a sentence; no failure means the key was accepted. */
export function modelTestMessage(failure: TestFailure | null): string {
  return failure === null
    ? "The provider accepted the key."
    : TEST_FAILURES[failure];
}
