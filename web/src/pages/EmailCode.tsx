import { Code, ConnectError } from "@connectrpc/connect";
import { useMutation } from "@connectrpc/connect-query";
import { useQueryClient } from "@tanstack/react-query";
import { type FormEvent, useState } from "react";
import { AuthService, Locale, Outcome } from "../gen/giftlist/auth/v1/auth_pb";
import { useI18n } from "../i18n";
import { outcomeName } from "../outcome";
import { useBusy } from "./useBusy";
import { useMoveOn } from "./useMoveOn";

function failedWith(error: Error | null, code: Code) {
  return error !== null && ConnectError.from(error).code === code;
}

// Asks for a code, then for what was mailed. With linking, the server sends it
// to the address of the pending proof, so no address is asked for.
export function EmailCode({
  codeAddress,
  linking = false,
}: {
  codeAddress: string;
  linking?: boolean;
}) {
  const { t, language } = useI18n();
  const queryClient = useQueryClient();
  const moveOn = useMoveOn();
  const busy = useBusy();
  const [address, setAddress] = useState("");
  const [code, setCode] = useState("");
  const [changing, setChanging] = useState(false);
  const locale = language === "en" ? Locale.EN : Locale.ES;

  const verify = useMutation(AuthService.method.verifyEmailCode, {
    onSuccess: async ({ outcome }) => {
      // A session or a proof changes what every page may show, and the sign-in
      // page redirects from the fresh answers. Any other outcome is named in
      // the URL.
      if (outcome === Outcome.SIGNED_IN || outcome === Outcome.JOIN) {
        await queryClient.resetQueries();
      } else {
        await moveOn("/sign-in", outcomeName(outcome));
      }
    },
  });
  const start = useMutation(AuthService.method.startEmailCode, {
    onSuccess: async () => {
      setChanging(false);
      setCode("");
      verify.reset();
      // The address to repeat comes from the server, so it survives a reload.
      await queryClient.invalidateQueries();
    },
  });

  const send = (event: FormEvent) => {
    event.preventDefault();
    start.mutate({ address, locale });
  };
  const check = (event: FormEvent) => {
    event.preventDefault();
    verify.mutate({ code: code.trim() });
  };
  const startError = start.isError && (
    <p role="alert">
      {failedWith(start.error, Code.InvalidArgument)
        ? t.invalidAddress
        : t.requestFailed}
    </p>
  );

  if (codeAddress === "" || changing) {
    if (linking) {
      return (
        <div className="stack">
          <button
            type="button"
            disabled={busy}
            onClick={() => start.mutate({ locale })}
          >
            {t.sendCode}
          </button>
          {startError}
        </div>
      );
    }
    return (
      <form onSubmit={send}>
        <label className="stack">
          {t.email}
          <input
            type="email"
            autoComplete="email"
            required
            value={address}
            onChange={(event) => {
              setAddress(event.target.value);
              // The message was about the earlier value.
              if (start.isError) {
                start.reset();
              }
            }}
          />
        </label>
        <button type="submit" disabled={busy}>
          {t.sendCode}
        </button>
        {startError}
      </form>
    );
  }

  return (
    <div className="stack">
      <p>{t.codeSent(codeAddress)}</p>
      <form onSubmit={check}>
        <label className="stack">
          {t.code}
          <input
            inputMode="numeric"
            autoComplete="one-time-code"
            required
            maxLength={8}
            value={code}
            onChange={(event) => {
              setCode(event.target.value);
              if (verify.isError) {
                verify.reset();
              }
            }}
          />
        </label>
        <button type="submit" disabled={busy}>
          {t.verify}
        </button>
        {verify.isError && (
          <p role="alert">
            {failedWith(verify.error, Code.InvalidArgument)
              ? t.invalidCode
              : t.requestFailed}
          </p>
        )}
      </form>
      <button
        type="button"
        disabled={busy}
        onClick={() =>
          start.mutate({ address: linking ? "" : codeAddress, locale })
        }
      >
        {/* With a link, the address above can be that of an earlier
            attempt: asking sends to the right one. */}
        {linking ? t.sendCode : t.resend}
      </button>
      {!linking && (
        <button type="button" onClick={() => setChanging(true)}>
          {t.otherEmail}
        </button>
      )}
      {startError}
    </div>
  );
}
