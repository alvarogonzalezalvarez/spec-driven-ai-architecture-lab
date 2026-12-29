import { Outcome } from "./gen/giftlist/auth/v1/auth_pb";

// An outcome as the sign-in page names it in its URL, like the Google callback
// does (spec 02, "How an outcome reaches the SPA").
export function outcomeName(outcome: Outcome): string {
  return (Outcome[outcome] ?? "").toLowerCase();
}
