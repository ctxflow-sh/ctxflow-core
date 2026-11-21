// https://nuxt.com/docs/api/configuration/nuxt-config
export default defineNuxtConfig({
  compatibilityDate: "2026-11-21",
  devtools: { enabled: true },
  modules: ["@nuxt/eslint"],
  typescript: { strict: true, typeCheck: false },
  runtimeConfig: {
    // Overridden at runtime by NUXT_DATABASE_URL.
    databaseUrl: "postgres://ctxflow:ctxflow@localhost:5432/ctxflow",
  },
});
