import { Code, ConnectError } from "@connectrpc/connect";
import { useMutation } from "@connectrpc/connect-query";
import { useQueryClient } from "@tanstack/react-query";
import { Link, Outlet } from "@tanstack/react-router";
import { useContext } from "react";
import { BrowserContext } from "./browser";
import { AuthService } from "./gen/giftlist/auth/v1/auth_pb";
import { languages, useI18n } from "./i18n";
import { useBusy } from "./pages/useBusy";
import { useViewer } from "./session";

function LanguageSwitch() {
  const { language, setLanguage, t } = useI18n();
  return (
    <fieldset className="languages">
      <legend className="visually-hidden">{t.language}</legend>
      {languages.map((option) => (
        <button
          key={option}
          type="button"
          lang={option}
          aria-pressed={option === language}
          onClick={() => setLanguage(option)}
        >
          {option.toUpperCase()}
        </button>
      ))}
    </fieldset>
  );
}

// Shown on every page with a session (spec 02, AC-45).
function SignOut() {
  const { t } = useI18n();
  const queryClient = useQueryClient();
  const { leave } = useContext(BrowserContext);
  // Also while something else is on its way: it would give a new session.
  const busy = useBusy();
  const done = () => {
    queryClient.clear();
    leave();
  };
  // The session had already ended.
  const ended = (error: ConnectError) =>
    ConnectError.from(error).code === Code.Unauthenticated;
  const signOut = useMutation(AuthService.method.signOut, {
    onSuccess: done,
    onError: (error) => {
      if (ended(error)) {
        done();
      }
    },
  });
  return (
    <>
      <button type="button" disabled={busy} onClick={() => signOut.mutate({})}>
        {t.signOut}
      </button>
      {signOut.error && !ended(signOut.error) && (
        <p role="alert">{t.signOutFailed}</p>
      )}
    </>
  );
}

export function Layout() {
  const viewer = useViewer();
  const { t } = useI18n();
  return (
    <>
      <header>
        <h1>Giftlist</h1>
        <LanguageSwitch />
        {viewer && (
          <>
            <Link to="/family">{t.familyTitle}</Link>
            <Link to="/account">{t.account}</Link>
            <SignOut />
          </>
        )}
      </header>
      <main>
        <Outlet />
      </main>
    </>
  );
}
