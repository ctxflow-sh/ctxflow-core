import { authKeyIssuer } from "../../http/credential-issuer";
import {
  createDemoProject,
  openDemoSession,
} from "../../demo-agent/demo-agent.service";
import { requireUserId } from "../../utils/tenant-context";
import { os } from "../base";
import { permission } from "../middleware";
import { toProject } from "./projects";

export const demoAgentRouter = {
  create: os.demoAgent.create
    .use(permission({ project: ["create"] }))
    .handler(async ({ context }) => {
      const { project, environmentId, sampleSpans } = await createDemoProject(
        context.tenant,
      );
      return { project: toProject(project), environmentId, sampleSpans };
    }),
  session: os.demoAgent.session
    .use(permission({ apiKey: ["create"] }))
    .handler(({ context }) =>
      openDemoSession(
        context.tenant,
        requireUserId(context.tenant),
        authKeyIssuer(),
      ),
    ),
};
