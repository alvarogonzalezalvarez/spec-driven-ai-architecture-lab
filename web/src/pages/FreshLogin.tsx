import { Code } from "@connectrpc/connect";
import { useMutation } from "@connectrpc/connect-query";
import { useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import {
  AuthService,
  CodePurpose,
  type GetViewerResponse,
  Locale,
} from "../gen/giftlist/auth/v1/auth_pb";
import { useI18n } from "../i18n";
import { CodeForm, failedWith } from "./CodeForm";
import { useBusy } from "./useBusy";

// Asks a signed-in person to prove their mailbox again, before anything of the
// account can be seen or changed (spec 02, AC-49).
export function FreshLogin({
  viewer,
  intro,
}: {
  viewer: GetViewerResponse;
  // Why the page asks, if not for the account.
  intro?: (address: string) => string;
}) {
  const { t, language } = useI18n();
  const queryClient = useQueryClient();
  const busy = useBusy();
  const [code, setCode] = useState("");
  // The server says which code waits, so it survives a reload (AC-67).
  const waiting =
    viewer.pendingCodePurpose === CodePurpose.FRESH_LOGIN
      ? viewer.pendingCodeAddress
      : "";

  // Whatever the answer, the session may no longer be what the page shows.
  const refresh = () => queryClient.invalidateQueries();
  const verify = useMutation(AuthService.method.verifyFreshLogin, {
    onSettled: refresh,
  });
  const start = useMutation(AuthService.method.startFreshLogin, {
    onSuccess: () => {
      setCode("");
      verify.reset();
    },
    onSettled: refresh,
  });
  const send = () =>
    start.mutate({ locale: language === "en" ? Locale.EN : Locale.ES });

  if (
    viewer.address === "" ||
    failedWith(start.error, Code.FailedPrecondition)
  ) {
    return <p role="status">{t.noAddress}</p>;
  }
  return (
    <div className="stack">
      <p>{(intro ?? t.verifyIntro)(viewer.address)}</p>
      {waiting === "" ? (
        <button type="button" disabled={busy} onClick={send}>
          {t.sendCode}
        </button>
      ) : (
        <>
          <p>{t.codeSent(waiting)}</p>
          <CodeForm
            code={code}
            onChange={(value) => {
              setCode(value);
              // The message was about the earlier value.
              if (verify.isError) {
                verify.reset();
              }
            }}
            onCheck={(value) => verify.mutate({ code: value })}
            disabled={busy}
            error={verify.error}
          />
          <button type="button" disabled={busy} onClick={send}>
            {t.resend}
          </button>
        </>
      )}
      {start.isError && <p role="alert">{t.requestFailed}</p>}
    </div>
  );
}
