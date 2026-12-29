import { useQueryClient } from "@tanstack/react-query";
import { useLocation, useNavigate } from "@tanstack/react-router";

// Where the sign-in page is. The invitation page shows it in place, and only a
// webview stays there long enough to act: leaving would drop the token from the
// address, which its "open in browser" menu needs (AC-43).
export function useSignInPath() {
  const onInvite = useLocation({
    select: (location) => location.pathname.startsWith("/invite/"),
  });
  return onInvite ? "." : "/sign-in";
}

// Goes to the start page, or to the sign-in page showing an outcome, after
// something changed what the server answers. "/sign-in" is for what keeps the
// invitation, "/" and "leave" for what ends it.
export function useMoveOn() {
  const signInPath = useSignInPath();
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  return async (to: "/" | "/sign-in" | "leave", outcome?: string) => {
    // Reset first: it empties the cache at once, so the next page does not
    // redirect from what was true before.
    await Promise.all([
      queryClient.resetQueries(),
      to === "/"
        ? navigate({ to })
        : navigate({
            to: to === "leave" ? "/sign-in" : signInPath,
            search: outcome ? { outcome } : {},
          }),
    ]);
  };
}
