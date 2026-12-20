import { defineConfig } from "@hey-api/openapi-ts";

// Generates the web app's API client from the OpenAPI document of the Go core (`ctxflow openapi`,
// committed as go/openapi.json). `pnpm api:generate` runs it, `pnpm check:api` fails when either file is stale.
export default defineConfig({
  input: "./go/openapi.json",
  output: { path: "app/src/generated/api", clean: true },
  plugins: [
    { name: "@hey-api/typescript", comments: false },
    { name: "@hey-api/client-fetch", baseUrl: "/api/v1" },
    {
      name: "@hey-api/sdk",
      comments: false,
      operations: { strategy: "flat" },
    },
    { name: "@tanstack/vue-query", comments: false },
    { name: "zod", comments: false },
  ],
});
