import { useQueryClient } from "@tanstack/react-query";
import { getRouteApi, Navigate } from "@tanstack/react-router";
import { useRef, useState } from "react";
import { useI18n } from "../i18n";
import { useSession, viewerKey } from "../session";
import { EndOthersOffer } from "./EndOthersOffer";
import { FreshLogin } from "./FreshLogin";
import { Identities } from "./Identities";
import { Sessions } from "./Sessions";
import { Waiting } from "./Waiting";

const route = getRouteApi("/account");

export function Account() {
  const { t } = useI18n();
  const { viewer, isPending, failed, outdated } = useSession();
  const queryClient = useQueryClient();
  // Where a link with Google ends (spec 02, "How an outcome reaches the SPA").
  const { outcome } = route.useSearch();
  const navigate = route.useNavigate();
  // Counts the changes made here, so that each one makes its own offer.
  const [changes, setChanges] = useState(0);
  const [offered, setOffered] = useState(outcome === "linked");
  const title = useRef<HTMLHeadingElement>(null);
  if (failed) {
    return <Waiting failed retry={() => queryClient.resetQueries()} />;
  }
  if (isPending) {
    return <p>{t.loading}</p>;
  }
  if (!viewer) {
    return <Navigate to="/sign-in" replace />;
  }
  // The server says whether the session is fresh: the clock of the device has
  // no say.
  const fresh = viewer.freshUntil !== undefined;
  // The outcome in the address is of an earlier moment: after anything else
  // happens it would no longer be true, and a reload would offer again.
  const forgetOutcome = () => void navigate({ search: {}, replace: true });
  const changed = () => {
    setChanges((n) => n + 1);
    setOffered(true);
    forgetOutcome();
  };
  const close = () => {
    setOffered(false);
    forgetOutcome();
    // The offer had the focus.
    title.current?.focus();
  };
  return (
    <div className="stack">
      <h2 ref={title} tabIndex={-1}>
        {t.accountTitle}
      </h2>
      {/* A code may have been sent that the page does not know of: asking
          again who the caller is shows it, without sending another. */}
      {outdated && (
        <div className="stack">
          <p role="alert">{t.refreshFailed}</p>
          <button
            type="button"
            onClick={() =>
              queryClient.invalidateQueries({ queryKey: viewerKey })
            }
          >
            {t.retry}
          </button>
        </div>
      )}
      {outcome === "linked" && <p role="status">{t.linked}</p>}
      {outcome === "link_refused" && <p role="alert">{t.linkRefused}</p>}
      {offered && (
        <EndOthersOffer
          key={changes}
          fresh={fresh}
          onEnded={forgetOutcome}
          onClose={close}
        />
      )}
      {fresh ? (
        <>
          <Identities viewer={viewer} onChanged={changed} />
          <Sessions />
        </>
      ) : (
        <FreshLogin viewer={viewer} />
      )}
    </div>
  );
}
