import {
  useInfiniteQuery,
  useQuery,
  useQueryClient,
} from "@tanstack/vue-query";
import { computed, toValue, watch, type MaybeRefOrGetter } from "vue";
import { toast } from "vue-sonner";
import { useCanManageLicense } from "@/composables/useLicenseStatus";
import { useSession } from "@/composables/useSession";
import {
  getNotificationSummaryQueryKey,
  getRebuildStatusOptions,
  listNotificationsInfiniteQueryKey,
  listNotificationsQueryKey,
} from "@/generated/api/@tanstack/vue-query.gen";
import {
  deleteNotification,
  getNotificationSummary,
  listNotifications,
  readAllNotifications,
  updateNotification,
} from "@/generated/api/sdk.gen";
import type {
  ListNotificationsData,
  NotificationsPageBody,
  NotificationsPatchBody,
  NotificationsSummaryBody,
} from "@/generated/api/types.gen";
import { cursorPages } from "@/lib/cursor-pages";
import { errorMessage } from "@/lib/errors";

const SUMMARY_REFRESH_MS = 5 * 60_000;
const REBUILD_REFRESH_MS = 30_000;

/** Whose notifications are read: the user and the active organization. */
function useViewerKey() {
  const session = useSession();
  return computed(() => [
    session.value?.user.id ?? null,
    session.value?.session.activeOrganizationId ?? null,
  ]);
}

/** When the latest summary was asked for, in ms: a list read after it already agrees with it. */
let summaryAskedAt = 0;

/**
 * The counts of the bell and the banner (`GET /api/v1/notifications/summary`). The key holds the user and the
 * organization, so every caller shares one request and a switch never shows the data of the old one.
 */
export function useNotificationSummary() {
  const session = useSession();
  const viewer = useViewerKey();
  const query = useQuery({
    queryKey: computed(() => [
      ...getNotificationSummaryQueryKey(),
      ...viewer.value,
    ]),
    queryFn: async ({ signal }) => {
      summaryAskedAt = Date.now();
      return (await getNotificationSummary({ signal, throwOnError: true }))
        .data;
    },
    enabled: computed(() => session.value != null),
    refetchInterval: SUMMARY_REFRESH_MS,
  });
  return { summary: query.data, refresh: () => void query.refetch() };
}

type ListFilter = Omit<NonNullable<ListNotificationsData["query"]>, "cursor">;

/** A list of notifications, a page at a time (`loadMore`). */
export function useNotificationList(filter: MaybeRefOrGetter<ListFilter>) {
  const viewer = useViewerKey();
  const query = useInfiniteQuery(
    computed(() => {
      const request = { query: toValue(filter) };
      return {
        queryKey: [
          ...listNotificationsInfiniteQueryKey(request),
          ...viewer.value,
        ],
        ...cursorPages<NotificationsPageBody>(
          async (at, signal) =>
            (
              await listNotifications({
                query: { ...request.query, ...at },
                signal,
                throwOnError: true,
              })
            ).data,
        ),
      };
    }),
  );
  return {
    items: computed(() =>
      (query.data.value?.pages ?? []).flatMap((p) => p.items),
    ),
    pending: query.isPending,
    error: query.error,
    hasMore: query.hasNextPage,
    loadingMore: query.isFetchingNextPage,
    loadMore: () => void query.fetchNextPage(),
    refetch: () => void query.refetch(),
  };
}

/** Reads the summary and every list of notifications again. */
export function useReloadNotifications() {
  const queryClient = useQueryClient();
  return async (): Promise<void> => {
    await Promise.all([
      queryClient.invalidateQueries({
        queryKey: getNotificationSummaryQueryKey(),
      }),
      queryClient.invalidateQueries({ queryKey: listNotificationsQueryKey() }),
    ]);
  };
}

/**
 * Reads the lists of notifications again when a new read of the summary (the window regains focus, the polling, an
 * action elsewhere) differs in its counts or its banner, so that an open list agrees with the bell and the banner.
 */
export function useListsFollowSummary(
  summary: MaybeRefOrGetter<NotificationsSummaryBody | undefined>,
): void {
  const queryClient = useQueryClient();
  watch(
    () => {
      const read = toValue(summary);
      return read === undefined
        ? null
        : JSON.stringify([
            read.unread,
            read.critical,
            read.banner?.ref ?? null,
          ]);
    },
    (now, before) => {
      // No summary before or after is a first load or a switch of user or organization: the lists load themselves.
      if (now === null || before === null) return;
      // An action reads the summary and the lists together: a list that is that new, or on its way, is not read twice.
      void queryClient.invalidateQueries(
        {
          queryKey: listNotificationsQueryKey(),
          predicate: (query) => query.state.dataUpdatedAt < summaryAskedAt,
        },
        { cancelRefetch: false },
      );
    },
  );
}

/**
 * Reads the notifications again every 30 seconds while data is being rebuilt after an upgrade, so `rebuild.pending`
 * goes away by itself. The rebuild status is for instance admins only (the call is refused to anyone else).
 */
export function useRebuildRefresh(): void {
  const enabled = useCanManageLicense();
  const reload = useReloadNotifications();
  const { data, dataUpdatedAt } = useQuery({
    ...getRebuildStatusOptions(),
    enabled,
    refetchInterval: (query) =>
      (query.state.data?.pending ?? 0) > 0 ? REBUILD_REFRESH_MS : false,
  });
  let pending = false;
  watch(
    dataUpdatedAt,
    () => {
      const now = (data.value?.pending ?? 0) > 0;
      // One more read after the last chain is rebuilt, to drop the notification.
      if (now || pending) void reload();
      pending = now;
    },
    { immediate: true },
  );
}

/**
 * What the user does with notifications; each action reads them again, also when it fails, and says whether it
 * worked.
 */
export function useNotificationActions() {
  const reload = useReloadNotifications();
  /** `done` runs after a success, before the notifications are read again. */
  async function run(
    request: () => Promise<unknown>,
    done?: () => void,
  ): Promise<boolean> {
    let worked = true;
    try {
      await request();
      done?.();
    } catch (e) {
      worked = false;
      toast.error(errorMessage(e, "Could not update the notification."));
    }
    await reload();
    return worked;
  }
  const mark = (ref: string, body: NotificationsPatchBody, done?: () => void) =>
    run(
      () => updateNotification({ path: { ref }, body, throwOnError: true }),
      done,
    );
  return {
    setRead: (ref: string, read: boolean) => mark(ref, { read }),
    setArchived: (ref: string, archived: boolean, done?: () => void) =>
      mark(ref, { archived }, done),
    remove: (ref: string, done?: () => void) =>
      run(
        () => deleteNotification({ path: { ref }, throwOnError: true }),
        done,
      ),
    restore: (ref: string) => mark(ref, { deleted: false }),
    readAll: () => run(() => readAllNotifications({ throwOnError: true })),
  };
}
