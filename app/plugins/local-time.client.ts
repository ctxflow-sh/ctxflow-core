import { markClientZone } from "#shared/format-time";

/** Times render in UTC on the server and on hydration; once hydration is done they switch to the viewer's zone. */
export default defineNuxtPlugin((nuxtApp) => {
  nuxtApp.hook("app:suspense:resolve", markClientZone);
});
