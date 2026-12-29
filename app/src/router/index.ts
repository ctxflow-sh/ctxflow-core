import { createRouter, createWebHistory } from "vue-router";
import { settleNotice } from "@/lib/notice";
import { emailConfirmedNotice, wasReplace } from "@/router/notices";
import { authGuard } from "@/router/guard";
import { authRoutes } from "@/router/routes/auth";
import { devRoutes } from "@/router/routes/dev";
import { environmentRoutes } from "@/router/routes/environments";
import { organizationRoutes } from "@/router/routes/organization";
import { projectRoutes } from "@/router/routes/projects";
import "@/router/types";

/** Creates the router. Call it after the address was cleaned of secrets: it reads the address at once. */
export function createAppRouter() {
  const router = createRouter({
    history: createWebHistory(),
    routes: [
      ...organizationRoutes,
      ...authRoutes,
      ...projectRoutes,
      ...environmentRoutes,
      ...devRoutes,
      {
        path: "/:path(.*)*",
        component: () => import("@/pages/NotFoundPage.vue"),
        meta: { layout: "auth" },
      },
    ],
  });
  // Before the session guard: it may send the user elsewhere (onboarding) and drop the query.
  router.beforeEach(emailConfirmedNotice);
  router.beforeEach(authGuard);
  router.afterEach((to) => settleNotice(to.path, wasReplace()));
  return router;
}
