import { useIsMutating } from "@tanstack/react-query";

// Whether a request that changes something is on its way. Using another account
// or rejecting only clears cookies: a verification or an acceptance already sent
// would still sign the person in, so the controls wait for each other.
export function useBusy() {
  return useIsMutating() > 0;
}
