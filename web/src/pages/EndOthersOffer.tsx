import { Code } from "@connectrpc/connect";
import { useMutation } from "@connectrpc/connect-query";
import { useQueryClient } from "@tanstack/react-query";
import { useEffect, useRef } from "react";
import { AuthService } from "../gen/giftlist/auth/v1/auth_pb";
import { useI18n } from "../i18n";
import { failedWith } from "./CodeForm";
import { useBusy } from "./useBusy";

// Offered after the ways in changed: whoever else is signed in stays so until
// their session is ended (spec 02, AC-57).
export function EndOthersOffer({
  fresh,
  onEnded,
  onClose,
}: {
  fresh: boolean;
  onEnded: () => void;
  onClose: () => void;
}) {
  const { t } = useI18n();
  const queryClient = useQueryClient();
  const busy = useBusy();
  const box = useRef<HTMLDivElement>(null);
  const end = useMutation(AuthService.method.endOtherSessions, {
    onSuccess: onEnded,
    onSettled: () => queryClient.invalidateQueries(),
  });
  // The offer appears above what was just pressed, and its buttons go once it
  // is taken: focus brings it to whoever does not see it happen.
  const { isSuccess } = end;
  // biome-ignore lint/correctness/useExhaustiveDependencies: again on success
  useEffect(() => {
    box.current?.focus();
  }, [isSuccess]);

  return (
    <div ref={box} tabIndex={-1} className="stack notice">
      <p role="status">{isSuccess ? t.othersEnded : t.offerEndOthers}</p>
      {!isSuccess && (
        <>
          {/* Ending them needs a fresh session: the form below asks for it. */}
          {fresh ? (
            <button
              type="button"
              disabled={busy}
              onClick={() => end.mutate({})}
            >
              {t.endThem}
            </button>
          ) : (
            <p>{t.verifyFirst}</p>
          )}
          <button type="button" disabled={busy} onClick={onClose}>
            {t.keepThem}
          </button>
          {end.isError && !failedWith(end.error, Code.FailedPrecondition) && (
            <p role="alert">{t.requestFailed}</p>
          )}
        </>
      )}
    </div>
  );
}
