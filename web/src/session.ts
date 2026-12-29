import { Code, ConnectError } from "@connectrpc/connect";
import { useQuery } from "@connectrpc/connect-query";
import { AuthService } from "./gen/giftlist/auth/v1/auth_pb";

export function useSession() {
  const { data, error, isPending, errorUpdateCount } = useQuery(
    AuthService.method.getViewer,
  );
  const refused =
    error !== null && ConnectError.from(error).code === Code.Unauthenticated;
  // A refusal wins over what an earlier answer left in the cache.
  return {
    viewer: refused ? undefined : data,
    // A refetch of a refused session is "pending" again to the query client,
    // and must not blank a page that already has its answer.
    isPending: isPending && errorUpdateCount === 0,
    failed: error !== null && !refused && data === undefined,
  };
}

// The caller, or undefined while unknown and without a session.
export function useViewer() {
  return useSession().viewer;
}
