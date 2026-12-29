import { useMutation } from "@connectrpc/connect-query";
import { getRouteApi, Link, Navigate } from "@tanstack/react-router";
import { useContext } from "react";
import { BrowserContext } from "../browser";
import { AuthService, PendingStep } from "../gen/giftlist/auth/v1/auth_pb";
import { useI18n } from "../i18n";
import type { Messages } from "../i18n/es";
import { CancelStep } from "./CancelStep";
import { EmailCode } from "./EmailCode";
import { useBusy } from "./useBusy";
import { useSignInPath } from "./useMoveOn";
import { useSignInState } from "./useSignInState";
import { Waiting } from "./Waiting";
import { WebviewNotice } from "./WebviewNotice";

const route = getRouteApi("/sign-in");

function GoogleButton({ returnTo }: { returnTo: string }) {
  const { t } = useI18n();
  const { assign } = useContext(BrowserContext);
  const busy = useBusy();
  const start = useMutation(AuthService.method.startGoogleLogin, {
    onSuccess: ({ authorizationUrl }) => assign(authorizationUrl),
  });
  return (
    <>
      <button
        type="button"
        disabled={busy}
        onClick={() => start.mutate({ returnTo })}
      >
        {t.google}
      </button>
      {start.isError && <p role="alert">{t.requestFailed}</p>}
    </>
  );
}

// The message of an outcome and which ways in it offers. join and confirm_link
// are not here: the server's pending step decides them.
function outcomeView(name: string | undefined, t: Messages) {
  const both = { google: true, email: true };
  switch (name) {
    // Only the invitation page names this one.
    case "invalid_invitation":
      return { ...both, message: t.invalidInvitation };
    case "failed":
      return { ...both, message: t.outcomeFailed };
    case "ask_operator":
      return { ...both, message: t.outcomeAskOperator };
    case "ask_operator_or_code":
      return { ...both, google: false, message: t.outcomeAskOperatorOrCode };
    case "use_google":
      return { ...both, email: false, message: t.outcomeUseGoogle };
    case "needs_invitation":
      return { ...both, message: t.outcomeNeedsInvitation };
    case "email_unverified":
      return { ...both, google: false, message: t.outcomeEmailUnverified };
    default:
      return { ...both, message: undefined };
  }
}

export function SignIn() {
  const { outcome } = route.useSearch();
  return <SignInContent outcome={outcome} />;
}

// Nothing is sent and nothing redirects until a button is pressed (AC-42). The
// invitation page shows it too, so that a webview keeps its address.
export function SignInContent({ outcome }: { outcome?: string }) {
  const { t } = useI18n();
  const signInPath = useSignInPath();
  const { options, viewer, failed, retry } = useSignInState();
  if (!options) {
    return <Waiting failed={failed} retry={retry} />;
  }
  // A session takes precedence over a pending proof.
  if (viewer) {
    return <Navigate to={options.invitationPending ? "/join" : "/"} replace />;
  }
  if (options.pendingStep === PendingStep.JOIN) {
    return <Navigate to="/join" replace />;
  }
  const webview = options.embeddedWebview && (
    <WebviewNotice
      link={options.openInBrowserUrl}
      intentLink={options.androidIntentUrl}
    />
  );
  if (options.pendingStep === PendingStep.CONFIRM_LINK) {
    return (
      <div className="stack">
        {webview}
        <p>{t.confirmLink}</p>
        <EmailCode codeAddress={options.codeAddress} linking />
        <CancelStep />
      </div>
    );
  }
  const view = outcomeView(outcome, t);
  const google =
    view.google && options.googleEnabled && !options.embeddedWebview;
  return (
    <div className="stack">
      <h2>{t.signInTitle}</h2>
      {view.message ? (
        <p role="status">{view.message}</p>
      ) : (
        options.invitationPending && <p>{t.invited}</p>
      )}
      {webview}
      {google && (
        <GoogleButton returnTo={options.invitationPending ? "/join" : "/"} />
      )}
      {view.email ? (
        <EmailCode codeAddress={options.codeAddress} />
      ) : (
        <Link to={signInPath} search={{}}>
          {t.otherEmail}
        </Link>
      )}
    </div>
  );
}
