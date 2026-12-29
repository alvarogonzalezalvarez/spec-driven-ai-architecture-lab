import { useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";

// Goes to the start page, or to the sign-in page showing an outcome, after
// something changed what the server answers.
export function useMoveOn() {
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  return async (to: "/" | "/sign-in", outcome?: string) => {
    // Reset first: it empties the cache at once, so the next page does not
    // redirect from what was true before.
    await Promise.all([
      queryClient.resetQueries(),
      to === "/"
        ? navigate({ to })
        : navigate({ to, search: outcome ? { outcome } : {} }),
    ]);
  };
}
