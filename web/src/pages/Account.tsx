import { useQueryClient } from "@tanstack/react-query";
import { Navigate } from "@tanstack/react-router";
import { useI18n } from "../i18n";
import { useSession } from "../session";
import { FreshLogin } from "./FreshLogin";
import { Sessions } from "./Sessions";
import { Waiting } from "./Waiting";

export function Account() {
  const { t } = useI18n();
  const { viewer, isPending, failed } = useSession();
  const queryClient = useQueryClient();
  if (failed) {
    return <Waiting failed retry={() => queryClient.resetQueries()} />;
  }
  if (isPending) {
    return null;
  }
  if (!viewer) {
    return <Navigate to="/sign-in" replace />;
  }
  return (
    <div className="stack">
      <h2>{t.accountTitle}</h2>
      {/* The server says whether the session is fresh: the clock of the device
          has no say. */}
      {viewer.freshUntil ? <Sessions /> : <FreshLogin viewer={viewer} />}
    </div>
  );
}
