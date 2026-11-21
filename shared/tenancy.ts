import { z } from "zod";

/** Body of `POST /api/projects`. */
export const createProjectSchema = z.object({
  name: z.string().trim().min(1).max(80),
});

/** Body of `POST /api/projects/:id/environments`. */
export const createEnvironmentSchema = z.object({
  name: z.string().trim().min(1).max(40),
});

/** Environments created with every project. */
export const DEFAULT_ENVIRONMENTS = [
  { name: "Development", slug: "dev" },
  { name: "Staging", slug: "staging" },
  { name: "Production", slug: "prod" },
] as const;
