import { defineNitroPlugin } from "nitropack/runtime";
import { readDemoAgentSetting } from "../demo-agent/demo-agent.config";
import { log } from "../log";

/** Warns at startup when `CTXFLOW_DEMO_AGENT_URL` is set but the demo agent cannot be turned on. */
export default defineNitroPlugin(() => {
  const { warning } = readDemoAgentSetting();
  if (warning !== undefined) log.warn(`demo-agent: ${warning}`);
});
