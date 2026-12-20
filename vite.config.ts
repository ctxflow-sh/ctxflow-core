import { fileURLToPath } from "node:url";
import tailwindcss from "@tailwindcss/vite";
import vue from "@vitejs/plugin-vue";
import { defineConfig } from "vite";

const at = (path: string): string =>
  fileURLToPath(new URL(path, import.meta.url));
const core = process.env.CTXFLOW_DEV_URL ?? "http://localhost:3000";

// The SPA (app/). The build goes to dist/app; `make -C go spa` embeds it in the Go binary.
export default defineConfig({
  root: at("./app"),
  plugins: [vue(), tailwindcss()],
  resolve: { alias: { "#shared": at("./shared"), "@": at("./app/src") } },
  publicDir: at("./public"),
  build: {
    outDir: at("./dist/app"),
    emptyOutDir: true,
    // `make -C go spa` copies public/ into the binary itself; do not copy it into the SPA output.
    copyPublicDir: false,
  },
  server: {
    port: 5173,
    // The port is fixed: the Go core accepts mutating requests only from the origin of CTXFLOW_BASE_URL, so for `pnpm dev`
    // set CTXFLOW_BASE_URL=http://localhost:5173 (the core refuses the dev origin otherwise).
    strictPort: true,
    // Dev: Vite serves the SPA with HMR; API calls go to the Go core (`go run ./cmd/ctxflow serve` in go/).
    proxy: { "/api": core, "/v1": core },
  },
});
