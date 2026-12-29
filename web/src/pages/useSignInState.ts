import { useQuery } from "@connectrpc/connect-query";
import { useQueryClient } from "@tanstack/react-query";
import { AuthService } from "../gen/giftlist/auth/v1/auth_pb";
import { useSession } from "../session";

// What the sign-in and join pages depend on. options is undefined until both
// answers are in, so that no page acts on half of them.
export function useSignInState() {
  const options = useQuery(AuthService.method.getSignInOptions);
  const session = useSession();
  const queryClient = useQueryClient();
  const failed = options.isError || session.failed;
  return {
    options: session.isPending || session.failed ? undefined : options.data,
    viewer: session.viewer,
    failed,
    // From scratch, so that the page waits for both answers again.
    retry: () => queryClient.resetQueries(),
  };
}
