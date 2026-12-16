import { fileURLToPath } from "node:url";
import tailwindcss from "@tailwindcss/vite";
import vue from "@vitejs/plugin-vue";
import { defineConfig } from "vite";

const at = (path: string): string =>
  fileURLToPath(new URL(path, import.meta.url));
const nitro = process.env.NITRO_DEV_URL ?? "http://localhost:3000";

// The SPA (app/). The build goes to dist/app; Nitro serves it (nitro.config.ts).
export default defineConfig({
  root: at("./app"),
  plugins: [vue(), tailwindcss()],
  resolve: { alias: { "#shared": at("./shared"), "@": at("./app/src") } },
  publicDir: at("./public"),
  build: {
    outDir: at("./dist/app"),
    emptyOutDir: true,
    // Nitro serves public/ itself (nitro.config.ts); do not copy it into the SPA output.
    copyPublicDir: false,
  },
  server: {
    port: 5173,
    // The dev server trusts only this origin for sign-in (server/http/auth.ts): never move to 5174.
    strictPort: true,
    // Dev: Vite serves the SPA with HMR; API calls go to the Nitro dev server (scripts/dev.ts).
    proxy: { "/api": nitro, "/v1": nitro },
  },
});
