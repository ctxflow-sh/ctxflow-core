import { VueQueryPlugin } from "@tanstack/vue-query";
import { createApp } from "vue";
import App from "./App.vue";
import { router } from "./router";
import "./assets/css/main.css";

createApp(App)
  .use(router)
  // The server's answer is the truth: no automatic retries of a refused request.
  .use(VueQueryPlugin, {
    queryClientConfig: { defaultOptions: { queries: { retry: false } } },
  })
  .mount("#app");
