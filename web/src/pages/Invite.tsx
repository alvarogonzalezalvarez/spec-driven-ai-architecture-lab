import { getRouteApi, Link, Navigate } from "@tanstack/react-router";
import { PendingStep } from "../gen/giftlist/auth/v1/auth_pb";
import { useI18n } from "../i18n";
import { JoinForm } from "./Join";
import { SignInContent } from "./SignIn";
import { useSignInState } from "./useSignInState";
import { Waiting } from "./Waiting";
import { WebviewNotice } from "./WebviewNotice";

const route = getRouteApi("/invite/$");

// The page behind an invitation link. The server has already put the token in a
// cookie, so the address can lose it, except in a webview, whose "open in
// browser" menu needs it there (AC-43): there everything happens on this page.
// Until the server has said which this is, the token stays.
export function Invite() {
  const { t } = useI18n();
  const { outcome } = route.useSearch();
  const { options, viewer, failed, retry } = useSignInState();
  if (!options) {
    return <Waiting failed={failed} retry={retry} />;
  }
  const joins =
    options.invitationPending &&
    (viewer !== undefined || options.pendingStep === PendingStep.JOIN);
  if (options.embeddedWebview) {
    if (!joins && !viewer) {
      return (
        <SignInContent
          outcome={
            outcome ??
            (options.invitationPending ? undefined : "invalid_invitation")
          }
        />
      );
    }
    return (
      <div className="stack">
        <WebviewNotice
          link={options.openInBrowserUrl}
          intentLink={options.androidIntentUrl}
        />
        {joins ? (
          <JoinForm
            family={options.invitationFamilyName}
            suggestedName={options.suggestedName}
            signedIn={viewer !== undefined}
          />
        ) : (
          <>
            <p role="status">{t.invalidInvitation}</p>
            <Link to="/">{t.backHome}</Link>
          </>
        )}
      </div>
    );
  }
  if (joins) {
    return <Navigate to="/join" replace />;
  }
  if (viewer) {
    return <Navigate to="/" replace />;
  }
  return (
    <Navigate
      to="/sign-in"
      search={
        options.invitationPending ? {} : { outcome: "invalid_invitation" }
      }
      replace
    />
  );
}
