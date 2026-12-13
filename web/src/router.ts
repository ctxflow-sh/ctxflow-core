import { createRouter, createWebHistory } from "vue-router";

export const router = createRouter({
  history: createWebHistory(),
  routes: [
    { path: "/", component: () => import("./pages/HomePage.vue") },
    {
      path: "/:path(.*)*",
      component: () => import("./pages/NotFoundPage.vue"),
    },
  ],
});
