/**
 * Query options for data that also changes outside this screen (the bot, MCP,
 * another member) and has no event stream: refetch when the app comes back to
 * the foreground and once a minute while it is visible. React Query pauses the
 * interval in a hidden tab.
 */
export const LIVE_QUERY = {
  refetchOnWindowFocus: true,
  refetchInterval: 60_000,
} as const;
