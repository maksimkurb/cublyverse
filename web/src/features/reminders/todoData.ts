import { useQueryClient, type QueryClient } from "@tanstack/react-query";

import type { TodoList } from "../../api/client";
import { LIVE_QUERY } from "../../api/live";
import { $api } from "../../api/query";

/** Query key of `GET /todo-lists`, as built by openapi-react-query. */
export const todoQueryKey = ["get", "/todo-lists"] as const;

/** Loads every list of the user; an open shared list is refreshed more often. */
export function useTodoLists(shared: boolean) {
  return $api.useQuery("get", "/todo-lists", undefined, shared ? { ...LIVE_QUERY, refetchInterval: 10_000 } : LIVE_QUERY);
}

/** People a list can be shared with, filtered by name or e-mail. */
export function useTodoPeople(query: string) {
  return $api.useQuery("get", "/todo-lists/people", { params: { query: { query: query.trim() || undefined } } });
}

function patchLists(queryClient: QueryClient, change: (lists: TodoList[]) => TodoList[]) {
  queryClient.setQueriesData<TodoList[]>({ queryKey: todoQueryKey, exact: false }, (lists) =>
    Array.isArray(lists) ? change(lists) : lists,
  );
}

/** Puts the list the server answered with into the cache. */
function store(queryClient: QueryClient, list: TodoList) {
  patchLists(queryClient, (lists) =>
    lists.some((item) => item.id === list.id) ? lists.map((item) => (item.id === list.id ? list : item)) : [...lists, list],
  );
}

export function useCreateTodoList() {
  const queryClient = useQueryClient();
  return $api.useMutation("post", "/todo-lists", { onSuccess: (list) => store(queryClient, list) });
}

export function useRenameTodoList() {
  const queryClient = useQueryClient();
  return $api.useMutation("patch", "/todo-lists/{id}", { onSuccess: (list) => store(queryClient, list) });
}

export function useDeleteTodoList() {
  const queryClient = useQueryClient();
  return $api.useMutation("delete", "/todo-lists/{id}", {
    onSuccess: (_, { params }) => patchLists(queryClient, (lists) => lists.filter((list) => list.id !== params.path.id)),
  });
}

export function useLeaveTodoList() {
  const queryClient = useQueryClient();
  return $api.useMutation("post", "/todo-lists/{id}/leave", {
    onSuccess: (_, { params }) => patchLists(queryClient, (lists) => lists.filter((list) => list.id !== params.path.id)),
  });
}

export function useShareTodoList() {
  const queryClient = useQueryClient();
  return $api.useMutation("put", "/todo-lists/{id}/members", { onSuccess: ({ list }) => store(queryClient, list) });
}

export function useAddTodoItem() {
  const queryClient = useQueryClient();
  return $api.useMutation("post", "/todo-lists/{id}/items", { onSuccess: (list) => store(queryClient, list) });
}

/**
 * Changes an item. The mark shows at once; the server state is read again after
 * the last of several quick taps, so an earlier answer cannot undo a later tap.
 */
export function useUpdateTodoItem() {
  const queryClient = useQueryClient();
  return $api.useMutation("patch", "/todo-lists/{id}/items/{item_id}", {
    onMutate: async ({ params, body }) => {
      await queryClient.cancelQueries({ queryKey: todoQueryKey });
      patchLists(queryClient, (lists) =>
        lists.map((list) =>
          list.id === params.path.id
            ? { ...list, items: list.items.map((item) => (item.id === params.path.item_id ? { ...item, ...body } : item)) }
            : list,
        ),
      );
    },
    onSettled: () => {
      if (queryClient.isMutating({ mutationKey: ["patch", "/todo-lists/{id}/items/{item_id}"] }) <= 1) {
        return queryClient.invalidateQueries({ queryKey: todoQueryKey });
      }
    },
  });
}

export function useDeleteTodoItem() {
  const queryClient = useQueryClient();
  return $api.useMutation("delete", "/todo-lists/{id}/items/{item_id}", { onSuccess: (list) => store(queryClient, list) });
}

export function useClearDoneTodoItems() {
  const queryClient = useQueryClient();
  return $api.useMutation("post", "/todo-lists/{id}/clear-done", { onSuccess: (list) => store(queryClient, list) });
}
