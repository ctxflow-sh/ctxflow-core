import { defineAsyncComponent, defineComponent, h, type Component } from "vue";
import { useRoute } from "vue-router";
import type { RouteRecordRaw } from "vue-router";

/**
 * A page of one project, mounted again when the project of the route changes (back / forward
 * between two projects), so none of its state or queries stay with the previous one.
 */
function perProject(load: () => Promise<Component>): Component {
  const page = defineAsyncComponent(load);
  return defineComponent({
    name: "PerProjectPage",
    setup() {
      const route = useRoute();
      return () => h(page, { key: String(route.params.id) });
    },
  });
}

/** The project list and the pages of one project. */
export const projectRoutes: RouteRecordRaw[] = [
  {
    path: "/projects",
    component: () => import("@/pages/ProjectsPage.vue"),
    meta: { layout: "default" },
  },
  {
    path: "/projects/:id",
    component: perProject(() => import("@/pages/ProjectPage.vue")),
    meta: { layout: "default" },
  },
  {
    path: "/projects/:id/end-users",
    component: perProject(() => import("@/pages/ProjectEndUsersPage.vue")),
    meta: { layout: "default" },
  },
];
