import { useQueries, useQueryClient, type QueryClient } from "@tanstack/react-query";

import type { HealthBucket, HealthKind, HealthMetric } from "../../api/client";
import { LIVE_QUERY } from "../../api/live";
import { $api } from "../../api/query";
import type { Chunk } from "./chart";
import { browserTimezone } from "./format";

/** Charts are not re-read while they move: only a new reading changes them. */
const CHART_CACHE = { staleTime: 5 * 60_000, gcTime: 30 * 60_000, refetchOnWindowFocus: false } as const;

/** Refreshes the diary after any change: a reading moves the hint, the charts and the averages. */
function invalidateHealth(queryClient: QueryClient) {
  return queryClient.invalidateQueries({
    predicate: (query) => typeof query.queryKey[1] === "string" && query.queryKey[1].startsWith("/health-diary"),
  });
}

/** The own diary first, then the diaries opened to the user. */
export function useHealthDiaries() {
  return $api.useQuery("get", "/health-diary/diaries", { params: { query: { timezone: browserTimezone() } } }, LIVE_QUERY);
}

/** Readings of a period, newest first, page by page. */
export function useHealthReadings(ownerId: string, filter: { kind?: HealthKind; from?: string; to?: string }) {
  return $api.useInfiniteQuery(
    "get",
    "/health-diary/diaries/{owner_id}/readings",
    { params: { path: { owner_id: ownerId }, query: filter } },
    { pageParamName: "cursor", initialPageParam: null, getNextPageParam: (page: { next_cursor?: string }) => page.next_cursor },
  );
}

/** Pieces of the chart; each is cached on its own. */
export function useHealthSeries(ownerId: string, metric: HealthMetric, bucket: HealthBucket, chunks: Chunk[]) {
  return useQueries({
    queries: chunks.map(({ from, to }) =>
      $api.queryOptions(
        "get",
        "/health-diary/diaries/{owner_id}/series",
        {
          params: {
            path: { owner_id: ownerId },
            query: {
              metric,
              bucket,
              timezone: browserTimezone(),
              ...(from === undefined ? {} : { from: new Date(from).toISOString() }),
              ...(to === undefined ? {} : { to: new Date(to).toISOString() }),
            },
          },
        },
        CHART_CACHE,
      ),
    ),
  });
}

/** Averages and counters of a period; the last answer stays while the next one loads. */
export function useHealthSummary(ownerId: string, metric: HealthMetric, from: string, to: string) {
  return $api.useQuery(
    "get",
    "/health-diary/diaries/{owner_id}/summary",
    { params: { path: { owner_id: ownerId }, query: { metric, from, to, timezone: browserTimezone() } } },
    CHART_CACHE,
  );
}

export function useHealthProfile(enabled = true) {
  return $api.useQuery("get", "/health-diary/profile", undefined, { enabled });
}

export function useHealthNorms() {
  return $api.useQuery("get", "/health-diary/norms", undefined, { staleTime: Infinity });
}

/** People who can read the own diary. */
export function useHealthViewers() {
  return $api.useQuery("get", "/health-diary/shares");
}

/** People the diary can be opened to, by name or e-mail. */
export function useHealthPeople(query: string) {
  return $api.useQuery("get", "/health-diary/people", { params: { query: { query: query.trim() || undefined } } });
}

/** Every change of the own diary, and leaving a foreign one. */
export function useHealthMutations() {
  const queryClient = useQueryClient();
  const options = { onSuccess: () => void invalidateHealth(queryClient) };
  return {
    create: $api.useMutation("post", "/health-diary/readings", options),
    update: $api.useMutation("put", "/health-diary/readings/{id}", options),
    remove: $api.useMutation("delete", "/health-diary/readings/{id}", options),
    saveProfile: $api.useMutation("put", "/health-diary/profile", options),
    share: $api.useMutation("put", "/health-diary/shares", options),
    leave: $api.useMutation("delete", "/health-diary/diaries/{owner_id}/access", options),
    send: $api.useMutation("post", "/health-diary/export"),
  };
}
