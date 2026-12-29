import { Code, ConnectError } from "@connectrpc/connect";
import { useQuery } from "@connectrpc/connect-query";
import { AuthService } from "./gen/giftlist/auth/v1/auth_pb";

// The caller, or undefined while unknown and without a session. A refusal wins
// over what an earlier answer left in the cache.
export function useViewer() {
  const { data, error } = useQuery(AuthService.method.getViewer);
  const refused =
    error !== null && ConnectError.from(error).code === Code.Unauthenticated;
  return refused ? undefined : data;
}
