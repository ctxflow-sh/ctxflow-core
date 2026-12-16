/**
 * The API contract: the single source of truth of the wire for the server, the client and the
 * OpenAPI documents. One file per domain, so tasks that add procedures never edit the same file.
 */
import { authContract } from "./auth";
import { credentialsContract } from "./credentials";
import { demoAgentContract } from "./demo-agent";
import { envActivityContract } from "./env-activity";
import { envReadsContract } from "./env-reads";
import { instanceContract } from "./instance";
import { licenseContract } from "./license";
import { oauthContract } from "./oauth";
import { orgContract } from "./org";
import { projectEnvironmentsContract } from "./project-environments";
import { projectsContract } from "./projects";

export const contract = {
  auth: authContract,
  instance: instanceContract,
  org: orgContract,
  license: licenseContract,
  projects: projectsContract,
  projectEnvironments: projectEnvironmentsContract,
  envReads: envReadsContract,
  envActivity: envActivityContract,
  credentials: credentialsContract,
  oauth: oauthContract,
  demoAgent: demoAgentContract,
};

export type Contract = typeof contract;
