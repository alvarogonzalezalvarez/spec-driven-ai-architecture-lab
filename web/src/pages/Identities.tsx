import { Code } from "@connectrpc/connect";
import { useMutation, useQuery } from "@connectrpc/connect-query";
import { useQueryClient } from "@tanstack/react-query";
import { type FormEvent, useContext, useRef, useState } from "react";
import { BrowserContext } from "../browser";
import {
  AuthService,
  CodePurpose,
  type GetViewerResponse,
  type Identity,
  Locale,
  Provider,
} from "../gen/giftlist/auth/v1/auth_pb";
import { useI18n } from "../i18n";
import { CodeForm, failedWith } from "./CodeForm";
import { useBusy } from "./useBusy";
import { Waiting } from "./Waiting";

type Changed = { onChanged: () => void };

// Sets the email identity: the address first, then the code mailed to it (spec
// 02, AC-53).
function AddEmail({
  viewer,
  onChanged,
  onStart,
}: Changed & { viewer: GetViewerResponse; onStart: () => void }) {
  const { t, language } = useI18n();
  const queryClient = useQueryClient();
  const busy = useBusy();
  const [address, setAddress] = useState("");
  const [code, setCode] = useState("");
  const [changing, setChanging] = useState(false);
  const locale = language === "en" ? Locale.EN : Locale.ES;
  // The server says which code waits, so it survives a reload (AC-67).
  const waiting =
    viewer.pendingCodePurpose === CodePurpose.ADD_EMAIL
      ? viewer.pendingCodeAddress
      : "";

  const current = viewer.identities.find((i) => i.provider === Provider.EMAIL);

  // Noted when the code is submitted: by the time of the answer, a refresh may
  // already show the new address as the current one.
  const changes = useRef(false);

  const refresh = () => queryClient.invalidateQueries();
  const verify = useMutation(AuthService.method.verifyAddEmail, {
    onSuccess: () => {
      setAddress("");
      // Verifying the address they already had changes no way in.
      if (changes.current) {
        onChanged();
      }
    },
    onSettled: refresh,
  });
  const start = useMutation(AuthService.method.startAddEmail, {
    onSuccess: () => {
      setChanging(false);
      setCode("");
    },
    onSettled: refresh,
  });
  const send = (to: string) => {
    onStart();
    verify.reset();
    start.mutate({ address: to, locale });
  };
  const submit = (event: FormEvent) => {
    event.preventDefault();
    send(address);
  };

  const taken = failedWith(verify.error, Code.AlreadyExists);
  const startError = start.isError && (
    <p role="alert">
      {failedWith(start.error, Code.InvalidArgument)
        ? t.invalidAddress
        : t.requestFailed}
    </p>
  );
  return (
    <div className="stack">
      {waiting === "" || changing ? (
        <form onSubmit={submit}>
          <label className="stack">
            {current ? t.changeEmail : t.addEmail}
            <input
              type="email"
              autoComplete="email"
              required
              value={address}
              onChange={(event) => {
                setAddress(event.target.value);
                // The messages were about the earlier value.
                start.reset();
                verify.reset();
              }}
            />
          </label>
          <button type="submit" disabled={busy}>
            {t.sendCodeThere}
          </button>
        </form>
      ) : (
        <>
          <p>{t.codeSent(waiting)}</p>
          <CodeForm
            code={code}
            onChange={(value) => {
              setCode(value);
              if (verify.isError) {
                verify.reset();
              }
            }}
            onCheck={(value) => {
              changes.current = waiting !== current?.email;
              verify.mutate({ code: value });
            }}
            disabled={busy}
            // A taken address is told below: the code is gone by then.
            error={taken ? null : verify.error}
          />
          <button type="button" disabled={busy} onClick={() => send(waiting)}>
            {t.resend}
          </button>
          <button type="button" onClick={() => setChanging(true)}>
            {t.otherEmail}
          </button>
        </>
      )}
      {taken && <p role="alert">{t.addressTaken}</p>}
      {startError}
    </div>
  );
}

function LinkGoogle({ onStart }: { onStart: () => void }) {
  const { t } = useI18n();
  const queryClient = useQueryClient();
  const { assign } = useContext(BrowserContext);
  const busy = useBusy();
  const options = useQuery(AuthService.method.getSignInOptions);
  const start = useMutation(AuthService.method.startGoogleLink, {
    onSuccess: ({ authorizationUrl }) => assign(authorizationUrl),
    onError: () => queryClient.invalidateQueries(),
  });
  // Without an answer there is no telling whether linking is offered.
  if (options.isError && !options.data) {
    return <Waiting failed retry={() => options.refetch()} />;
  }
  // Google refuses the browsers of other apps.
  if (!options.data?.googleEnabled || options.data.embeddedWebview) {
    return null;
  }
  return (
    <>
      <button
        type="button"
        disabled={busy}
        onClick={() => {
          onStart();
          start.mutate({});
        }}
      >
        {t.linkGoogle}
      </button>
      {start.isError && <p role="alert">{t.requestFailed}</p>}
    </>
  );
}

// The caller's ways in, and changing them (spec 02, "One address, one user").
export function Identities({
  viewer,
  onChanged,
}: Changed & { viewer: GetViewerResponse }) {
  const { t } = useI18n();
  const queryClient = useQueryClient();
  const busy = useBusy();
  const unlink = useMutation(AuthService.method.unlinkIdentity, {
    onSuccess: onChanged,
    onSettled: () => queryClient.invalidateQueries(),
  });
  const { identities } = viewer;
  // What the server refuses: an account without a way in or without a verified
  // address (AC-56).
  const needed = (identity: Identity) =>
    !identities.some((other) => other !== identity && other.email !== "");
  const name = (identity: Identity) =>
    identity.provider === Provider.GOOGLE ? "Google" : t.emailIdentity;

  return (
    <section className="stack">
      <h3>{t.identities}</h3>
      <ul className="entries">
        {identities.map((identity) => (
          <li key={identity.provider} className="stack">
            <strong id={`identity-${identity.provider}`}>
              {name(identity)}
            </strong>
            <span>{identity.email || t.noVerifiedAddress}</span>
            <button
              type="button"
              disabled={busy || needed(identity)}
              aria-describedby={`identity-${identity.provider}`}
              onClick={() => unlink.mutate({ provider: identity.provider })}
            >
              {t.unlink}
            </button>
          </li>
        ))}
      </ul>
      {identities.some(needed) && <p>{t.lastIdentity}</p>}
      {/* One that was already gone is what was asked for. */}
      {unlink.isError && !failedWith(unlink.error, Code.NotFound) && (
        <p role="alert">{t.requestFailed}</p>
      )}
      <AddEmail viewer={viewer} onChanged={onChanged} onStart={unlink.reset} />
      {!identities.some((i) => i.provider === Provider.GOOGLE) && (
        <LinkGoogle onStart={unlink.reset} />
      )}
    </section>
  );
}
