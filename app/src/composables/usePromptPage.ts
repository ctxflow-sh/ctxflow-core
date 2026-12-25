import { useQuery } from "@tanstack/vue-query";
import { useTitle } from "@vueuse/core";
import { useRoute } from "vue-router";
import { useEnvironmentView } from "@/composables/useEnvironmentView";
import { getPromptOptions } from "@/generated/api/@tanstack/vue-query.gen";

/** The environment and the prompt of the route, for a page of one prompt. */
export function usePromptPage() {
  const env = useEnvironmentView();
  const route = useRoute();
  const prompt = useQuery({
    ...getPromptOptions({
      path: {
        projectId: env.projectId,
        promptId: String(route.params.promptId),
      },
    }),
    refetchOnMount: "always",
  });
  useTitle(
    () =>
      `${prompt.data.value?.name ?? "Prompt"} · ${env.environmentName.value} · ctxflow`,
  );
  return { env, prompt };
}
