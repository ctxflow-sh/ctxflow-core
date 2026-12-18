import { setupStack } from "../support/stack.ts";
import type { TestProject } from "vitest/node";

declare module "vitest" {
  export interface ProvidedContext {
    /** Superuser URL: seeds data (a superuser bypasses RLS). */
    adminUrl: string;
    /** `ctxflow_app` URL: the role the app runs as, subject to RLS. */
    appUrl: string;
  }
}

/** Real Postgres, migrated, and the Go server built once; see `setupStack`. */
export default function setup(project: TestProject): () => void {
  const stack = setupStack("IT");
  project.provide("adminUrl", stack.adminUrl);
  project.provide("appUrl", stack.appUrl);
  return stack.down;
}
