import { createRouter, createWebHistory } from "vue-router";
import { authGuard } from "@/router/guard";
import { authRoutes } from "@/router/routes/auth";
import { devRoutes } from "@/router/routes/dev";
import { environmentRoutes } from "@/router/routes/environments";
import { organizationRoutes } from "@/router/routes/organization";
import { projectRoutes } from "@/router/routes/projects";
import "@/router/types";

export const router = createRouter({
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

router.beforeEach(authGuard);
