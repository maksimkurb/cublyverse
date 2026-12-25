import { useQueryClient } from "@tanstack/react-query";

import { LIVE_QUERY } from "../../api/live";
import type { ApiError, CreateReminderRequest } from "../../api/client";
import { $api } from "../../api/query";

/** Query key of `GET /reminders`, as built by openapi-react-query. */
export const remindersQueryKey = ["get", "/reminders"] as const;

/** Loads the reminders of one space. */
export function useRemindersQuery(spaceId: string) {
  return $api.useQuery("get", "/reminders", { params: { query: { space_id: spaceId } } }, { ...LIVE_QUERY, enabled: spaceId !== "" });
}

/** Creates one reminder. */
export function useCreateReminder() {
  const queryClient = useQueryClient();
  return $api.useMutation("post", "/reminders", {
    onSuccess: () => queryClient.invalidateQueries({ queryKey: remindersQueryKey }),
  });
}

/** Replaces one reminder. */
export function useUpdateReminder() {
  const queryClient = useQueryClient();
  return $api.useMutation("put", "/reminders/{id}", {
    onSuccess: () => queryClient.invalidateQueries({ queryKey: remindersQueryKey }),
  });
}

/** Switches one reminder on or off; the rest of the rule stays as stored. */
export function useSetReminderEnabled() {
  const queryClient = useQueryClient();
  return $api.useMutation("patch", "/reminders/{id}", {
    onSuccess: () => queryClient.invalidateQueries({ queryKey: remindersQueryKey }),
  });
}

/** Deletes one reminder. */
export function useDeleteReminder() {
  const queryClient = useQueryClient();
  return $api.useMutation("delete", "/reminders/{id}", {
    onSuccess: () => queryClient.invalidateQueries({ queryKey: remindersQueryKey }),
  });
}

/** Confirms the pending occurrence, like «Выполнено» in the chat. */
export function useCompleteReminder() {
  const queryClient = useQueryClient();
  return $api.useMutation("post", "/reminders/{id}/complete", {
    onSuccess: () => queryClient.invalidateQueries({ queryKey: remindersQueryKey }),
  });
}

/** Error type of every generated operation. */
export type ReminderApiError = ApiError;

/** Request body of one create call. */
export type ReminderCreateBody = CreateReminderRequest;
