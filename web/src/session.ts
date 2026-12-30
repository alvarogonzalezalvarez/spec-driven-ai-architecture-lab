import { Code, ConnectError } from "@connectrpc/connect";
import { createConnectQueryKey, useQuery } from "@connectrpc/connect-query";
import { matchQuery, QueryCache, QueryClient } from "@tanstack/react-query";
import { AuthService } from "./gen/giftlist/auth/v1/auth_pb";

export const viewerKey = createConnectQueryKey({
  schema: AuthService.method.getViewer,
  cardinality: "finite",
});

// retry is off on purpose: the health indicator must show a failure immediately,
// and a refused session must not be asked again with backoff.
export function newQueryClient() {
  return new QueryClient({
    defaultOptions: { queries: { retry: false } },
    queryCache: new QueryCache({
      // A refused session takes the place of the viewer that an earlier answer
      // left, so that a later network failure cannot bring it back. Only this
      // query: the others would not expect their data to be null.
      onError: (error, query) => {
        if (
          matchQuery({ queryKey: viewerKey }, query) &&
          ConnectError.from(error).code === Code.Unauthenticated
        ) {
          query.setState({ data: null, error: null, status: "success" });
        }
      },
    }),
  });
}

export function useSession() {
  const { data, error, isPending, errorUpdateCount } = useQuery(
    AuthService.method.getViewer,
  );
  return {
    // null is a refused session.
    viewer: data ?? undefined,
    // A refetch after a failure with no answer is "pending" again to the query
    // client, and must not blank a page that already shows one.
    isPending: isPending && errorUpdateCount === 0,
    failed: error !== null && data === undefined,
    // What the page shows is from before a refresh that failed.
    outdated: error !== null && data !== undefined && data !== null,
  };
}

// The caller, or undefined while unknown and without a session.
export function useViewer() {
  return useSession().viewer;
}
