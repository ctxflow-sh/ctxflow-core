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
import { stashActivationTokenFromAddress } from "@/lib/license-token";
import { router } from "@/router";
import "@/assets/css/main.css";

// Before the router reads the address: the activation token must not be lost to a redirect.
const clearTokenFragment = stashActivationTokenFromAddress();
applyColorMode();
// There is no server render: times show in the viewer's zone from the first paint.
markClientZone();

createApp(App)
  .use(router)
  // The server's answer is the truth: no automatic retries of a refused request.
  .use(VueQueryPlugin, {
    queryClientConfig: { defaultOptions: { queries: { retry: false } } },
  })
  .mount("#app");

// The router rewrites the address on its first navigation; the fragment goes once it is ready.
if (clearTokenFragment !== null) void router.isReady().then(clearTokenFragment);
