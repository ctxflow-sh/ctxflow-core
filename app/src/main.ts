/// <reference types="vite/client" />
import "@fontsource/jetbrains-mono/400.css";
import "@fontsource/jetbrains-mono/500.css";
import "@fontsource/jetbrains-mono/600.css";
import "@fontsource/space-grotesk/400.css";
import "@fontsource/space-grotesk/500.css";
import "@fontsource/space-grotesk/600.css";
import "@fontsource/space-grotesk/700.css";
import { VueQueryPlugin } from "@tanstack/vue-query";
import { createApp } from "vue";
import { markClientZone } from "#shared/format-time";
import App from "@/App.vue";
import { applyColorMode } from "@/composables/useColorMode";
import {
  installChunkReload,
  isChunkLoadError,
  isReloading,
  showLoadError,
} from "@/lib/chunk-reload";
import { stashActivationTokenFromAddress } from "@/lib/license-token";
import { createAppRouter } from "@/router";
import "@/assets/css/main.css";

// Before the router is created (it reads the address): the activation token must reach neither a redirect nor the server.
stashActivationTokenFromAddress();
applyColorMode();
// There is no server render: times show in the viewer's zone from the first paint.
markClientZone();

const router = createAppRouter();
installChunkReload(router);

const app = createApp(App)
  .use(router)
  // The server's answer is the truth: no automatic retries of a refused request.
  .use(VueQueryPlugin, {
    queryClientConfig: {
      defaultOptions: {
        // No refetch on focus or reconnect: the analytic reads are heavy and the views say when to read again.
        queries: {
          retry: false,
          refetchOnWindowFocus: false,
          refetchOnReconnect: false,
        },
        // A mutation's variables and result (license keys, activation tokens, API key secrets)
        // must not outlive the component that sent it: drop it from the cache on unmount.
        mutations: { gcTime: 0 },
      },
    },
  });

// Mounted once the first navigation (and its guard) ended: before it the route is the start
// location, which would pick the default layout on a login page.
try {
  await router.isReady();
  app.mount("#app");
} catch (error) {
  // A first page whose chunk is still missing after the one reload (see chunk-reload).
  const root = document.getElementById("app");
  // A reload under way is the answer to this error: nothing to report.
  if (!isReloading()) {
    if (!isChunkLoadError(error) || root === null) throw error;
    showLoadError(root);
  }
}
