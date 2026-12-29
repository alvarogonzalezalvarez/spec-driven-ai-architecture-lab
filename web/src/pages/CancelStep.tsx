import { useMutation } from "@connectrpc/connect-query";
import { AuthService } from "../gen/giftlist/auth/v1/auth_pb";
import { useI18n } from "../i18n";
import { useMoveOn } from "./useMoveOn";

// "Use another account": drops what waits and keeps the invitation (AC-65).
export function CancelStep() {
  const { t } = useI18n();
  const moveOn = useMoveOn();
  const cancel = useMutation(AuthService.method.cancelPendingStep, {
    onSuccess: () => moveOn("/sign-in"),
  });
  return (
    <>
      <button
        type="button"
        disabled={cancel.isPending}
        onClick={() => cancel.mutate({})}
      >
        {t.otherAccount}
      </button>
      {cancel.isError && <p role="alert">{t.requestFailed}</p>}
    </>
  );
}
