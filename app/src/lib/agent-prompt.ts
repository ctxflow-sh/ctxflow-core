/** The prompt a developer pastes into a coding agent. Fixed text: it never carries the API key. */
import { DOCS } from "#shared/docs";

/**
 * Prompt that makes a coding agent set up ctxflow tracing in the user's project. It names the
 * environment variables and the guides, never their values: it takes no secret by design.
 */
export function agentPrompt(): string {
  return `Set up ctxflow tracing in this project.
1. Read the guide first and follow it: ${DOCS.quickstart}
   JavaScript/TypeScript: ${DOCS.instrumentJavascript}
   PHP: ${DOCS.instrumentPhp}
2. Detect the language (Python, JavaScript/TypeScript or PHP). Install the matching ctxflow SDK.
3. Initialise the SDK once at app start, as the guide shows.
4. Configuration comes from environment variables only: OTEL_EXPORTER_OTLP_TRACES_ENDPOINT,
   OTEL_EXPORTER_OTLP_TRACES_HEADERS and OTEL_EXPORTER_OTLP_PROTOCOL. Use the values ctxflow
   shows next to the key, as given. Read them from the environment or a .env file.
   With a collector, follow the guide instead.
   Do not ask me to paste the API key in chat. Do not write it in any file you commit.
5. Add .env to .gitignore if it is missing. Add a .env.example with empty values.
6. Tell me which variables I must set. I will add the key myself.
7. Run the app once (or \`ctxflow-otel check\` for Python) and report what you see.
8. Success: the ctxflow Overview page leaves "Waiting for the first trace".
Do not change business logic. Keep the diff small.`;
}
