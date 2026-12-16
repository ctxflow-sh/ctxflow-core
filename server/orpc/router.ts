import { os } from "./base";
import { withoutLargeReadOutput, validateAllOutputs } from "./infra/output";
import { authRouter } from "./procedures/auth";
import { credentialsRouter } from "./procedures/credentials";
import { demoAgentRouter } from "./procedures/demo-agent";
import { envActivityRouter } from "./procedures/env-activity";
import { envReadsRouter } from "./procedures/env-reads";
import { instanceRouter } from "./procedures/instance";
import { licenseRouter } from "./procedures/license";
import { oauthRouter } from "./procedures/oauth";
import { orgRouter } from "./procedures/org";
import { projectEnvironmentsRouter } from "./procedures/project-environments";
import { projectsRouter } from "./procedures/projects";

const implemented = os.router({
  auth: authRouter,
  instance: instanceRouter,
  org: orgRouter,
  license: licenseRouter,
  projects: projectsRouter,
  projectEnvironments: projectEnvironmentsRouter,
  envReads: envReadsRouter,
  envActivity: envActivityRouter,
  credentials: credentialsRouter,
  oauth: oauthRouter,
  demoAgent: demoAgentRouter,
});

/** The router that serves requests: see `withoutLargeReadOutput` for what production skips. */
export const router = validateAllOutputs()
  ? implemented
  : withoutLargeReadOutput(implemented);
