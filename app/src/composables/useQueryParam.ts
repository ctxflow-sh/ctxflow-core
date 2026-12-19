import { useRoute } from "vue-router";

/** Reader of the current route's query: the first string value of a parameter, `""` when absent. */
export function useQueryParam(): (name: string) => string {
  const route = useRoute();
  return (name) => {
    const raw = route.query[name];
    const first = Array.isArray(raw) ? raw[0] : raw;
    return typeof first === "string" ? first : "";
  };
}
