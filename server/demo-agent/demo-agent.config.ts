/** Configuration of the demo agent integration, read from the environment at call time (as on Workers). */

const URL_ENV = "CTXFLOW_DEMO_AGENT_URL";
const SECRET_ENV = "CTXFLOW_DEMO_AGENT_SECRET";
const OTLP_ENV = "CTXFLOW_DEMO_AGENT_OTLP_ENDPOINT";
const MIN_SECRET_LENGTH = 32;
/** Path of the MCP server (`server/api/v1/mcp.ts`). */
const MCP_PATH = "/api/v1/mcp";

/** The demo agent service as the core knows it. */
export interface DemoAgentConfig {
  /** Base URL of the service, with no trailing slash. */
  url: string;
  /** Origin of the service: the audience of the embed token. */
  origin: string;
  /** Shared secret: bearer of the service API and key of the embed token. */
  secret: string;
  /** Where the service sends its traces. */
  otlpEndpoint: string;
  /** The MCP endpoint of this core, where the service reads the demo project. */
  mcpUrl: string;
}

/** What the environment says: the config, or null (the demo is off) with the reason when the URL is set but unusable. */
export interface DemoAgentSetting {
  config: DemoAgentConfig | null;
  warning?: string;
}

/** `value` without its trailing slashes. */
function trimTrailingSlashes(value: string): string {
  let end = value.length;
  while (end > 0 && value[end - 1] === "/") end--;
  return value.slice(0, end);
}

/** Parses `value` as an https URL, or http on localhost; undefined when it is neither. */
function serviceUrl(value: string): URL | undefined {
  try {
    const url = new URL(value);
    const local = url.hostname === "localhost" || url.hostname === "127.0.0.1";
    if (url.protocol === "https:" || (url.protocol === "http:" && local)) {
      return url;
    }
  } catch {
    // Not a URL: reported by the caller.
  }
  return undefined;
}

/** Reads the demo agent setting. The demo is off when the URL is unset; a bad URL or secret turns it off with a warning. */
export function readDemoAgentSetting(
  env: NodeJS.ProcessEnv = process.env,
): DemoAgentSetting {
  const raw = env[URL_ENV]?.trim() ?? "";
  if (raw === "") return { config: null };
  const url = serviceUrl(raw);
  if (url === undefined) {
    return {
      config: null,
      warning: `${URL_ENV} must be an https URL (or http on localhost): the demo agent is off`,
    };
  }
  const secret = env[SECRET_ENV]?.trim() ?? "";
  if (secret.length < MIN_SECRET_LENGTH) {
    return {
      config: null,
      warning: `${SECRET_ENV} is required (at least ${MIN_SECRET_LENGTH} characters) when ${URL_ENV} is set: the demo agent is off`,
    };
  }
  const authUrl = env.BETTER_AUTH_URL?.trim() ?? "";
  const otlp =
    env[OTLP_ENV]?.trim() || `${trimTrailingSlashes(authUrl)}/v1/traces`;
  if (!URL.canParse(otlp)) {
    return {
      config: null,
      warning: `${OTLP_ENV} (or BETTER_AUTH_URL) must give a valid URL: the demo agent is off`,
    };
  }
  const mcpUrl = `${trimTrailingSlashes(authUrl)}${MCP_PATH}`;
  if (!URL.canParse(mcpUrl)) {
    return {
      config: null,
      warning: `BETTER_AUTH_URL must give a valid URL: the demo agent is off`,
    };
  }
  return {
    config: {
      url: trimTrailingSlashes(raw),
      origin: url.origin,
      secret,
      otlpEndpoint: otlp,
      mcpUrl,
    },
  };
}

/** The demo agent config, or null when the demo is off. */
export function demoAgentConfig(): DemoAgentConfig | null {
  return readDemoAgentSetting().config;
}
