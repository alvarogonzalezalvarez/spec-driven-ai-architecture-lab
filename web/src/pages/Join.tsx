import { Code, ConnectError } from "@connectrpc/connect";
import { useMutation } from "@connectrpc/connect-query";
import { useQueryClient } from "@tanstack/react-query";
import { Navigate } from "@tanstack/react-router";
import { type FormEvent, useState } from "react";
import {
  AuthService,
  Outcome,
  PendingStep,
} from "../gen/giftlist/auth/v1/auth_pb";
import { useI18n } from "../i18n";
import { outcomeName } from "../outcome";
import { CancelStep } from "./CancelStep";
import { useBusy } from "./useBusy";
import { useMoveOn } from "./useMoveOn";
import { useSignInState } from "./useSignInState";
import { Waiting } from "./Waiting";

export function JoinForm({
  family,
  suggestedName,
  signedIn,
}: {
  family: string;
  suggestedName: string;
  signedIn: boolean;
}) {
  const { t } = useI18n();
  const queryClient = useQueryClient();
  const moveOn = useMoveOn();
  const busy = useBusy();
  const [name, setName] = useState(suggestedName);
  const reject = useMutation(AuthService.method.rejectInvitation, {
    onSuccess: () => moveOn(signedIn ? "/" : "leave"),
  });
  const cancel = useMutation(AuthService.method.cancelPendingStep);
  const accept = useMutation(AuthService.method.acceptInvitation, {
    onSuccess: async ({ outcome }) => {
      if (outcome === Outcome.SIGNED_IN) {
        await moveOn("/");
        return;
      }
      // With a session the sign-in page shows nothing: the refusal stays here.
      if (signedIn) {
        return;
      }
      // The server keeps the proof of an emailed code that it refused, which
      // would bring the person back to this form.
      await cancel.mutateAsync({});
      await moveOn("/sign-in", outcomeName(outcome));
    },
    onError: async (error) => {
      // The proof or the session ran out.
      if (ConnectError.from(error).code === Code.Unauthenticated) {
        await queryClient.resetQueries();
      }
    },
  });
  const failure = accept.error && ConnectError.from(accept.error).code;

  if (signedIn && accept.data && accept.data.outcome !== Outcome.SIGNED_IN) {
    return (
      <div className="stack">
        <p role="status">{t.outcomeNeedsInvitation}</p>
        <button type="button" onClick={() => moveOn("/")}>
          {t.continue}
        </button>
      </div>
    );
  }

  if (failure === Code.AlreadyExists) {
    // Forgetting the invitation is what is left to do with it.
    return (
      <div className="stack">
        <p role="status">{t.alreadyMember}</p>
        <button type="button" disabled={busy} onClick={() => reject.mutate({})}>
          {t.continue}
        </button>
        {reject.isError && <p role="alert">{t.requestFailed}</p>}
      </div>
    );
  }

  const join = (event: FormEvent) => {
    event.preventDefault();
    accept.mutate({ displayName: name });
  };
  return (
    <div className="stack">
      <h2>{t.joinTitle(family)}</h2>
      <form onSubmit={join}>
        <label className="stack">
          {t.displayName}
          <input
            autoComplete="name"
            required
            maxLength={80}
            value={name}
            onChange={(event) => {
              setName(event.target.value);
              if (accept.isError) {
                accept.reset();
              }
            }}
          />
        </label>
        <button type="submit" disabled={busy}>
          {t.accept}
        </button>
        {accept.isError && (
          <p role="alert">
            {failure === Code.InvalidArgument ? t.invalidName : t.requestFailed}
          </p>
        )}
      </form>
      <button type="button" disabled={busy} onClick={() => reject.mutate({})}>
        {t.reject}
      </button>
      {reject.isError && <p role="alert">{t.requestFailed}</p>}
      {!signedIn && <CancelStep />}
    </div>
  );
}

export function Join() {
  const { options, viewer, failed, retry } = useSignInState();
  if (!options) {
    return <Waiting failed={failed} retry={retry} />;
  }
  const proved = options.pendingStep === PendingStep.JOIN;
  if (!options.invitationPending || (!viewer && !proved)) {
    return <Navigate to={viewer ? "/" : "/sign-in"} replace />;
  }
  return (
    <JoinForm
      family={options.invitationFamilyName}
      suggestedName={options.suggestedName}
      signedIn={viewer !== undefined}
    />
  );
}
