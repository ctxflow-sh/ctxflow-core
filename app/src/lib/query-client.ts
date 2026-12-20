import { QueryClient } from "@tanstack/vue-query";
import { getAuthProvidersOptions } from "@/generated/api/@tanstack/vue-query.gen";

/**
 * The app's query client. It lives outside a component so the router guard can read through the
 * same cache as the pages.
 */
export const queryClient = new QueryClient({
  defaultOptions: {
    // No refetch on focus or reconnect: the analytic reads are heavy and the views say when to read again.
    queries: {
      // The server's answer is the truth: no automatic retries of a refused request.
      retry: false,
      refetchOnWindowFocus: false,
      refetchOnReconnect: false,
    },
    // A mutation's variables and result (license keys, activation tokens, API key secrets)
    // must not outlive the component that sent it: drop it from the cache on unmount.
    mutations: { gcTime: 0 },
  },
});

/**
 * The sign-in methods and setup state of the instance. The guard and the sign-in and setup pages
 * read it with these options, so one request serves a page visit.
 */
export function authProvidersQueryOptions(): ReturnType<
  typeof getAuthProvidersOptions
> & { staleTime: number } {
  return {
    ...getAuthProvidersOptions(),
    staleTime: 30_000,
  };
}
