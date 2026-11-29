import { QueryClient } from "@tanstack/react-query";
import { ApiError } from "@cotask/core";

/** Makes a query client with the options of the app. */
export function newQueryClient(): QueryClient {
  return new QueryClient({
    defaultOptions: {
      queries: {
        staleTime: 10_000,
        retry: (failureCount, error) => {
          // Never retry auth/client errors.
          if (error instanceof ApiError && error.status < 500) return false;
          return failureCount < 2;
        },
        refetchOnWindowFocus: false,
      },
    },
  });
}

/**
 * The client of the data of the user that is not in a team: the list of
 * teams. Each team has a client of its own, see TeamScope.
 */
export const rootQueryClient = newQueryClient();
