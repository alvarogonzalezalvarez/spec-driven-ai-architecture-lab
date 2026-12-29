import { useQuery } from "@connectrpc/connect-query";
import { useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { AuthService } from "../gen/giftlist/auth/v1/auth_pb";
import {
  HealthService,
  ServingStatus,
} from "../gen/giftlist/health/v1/health_pb";
import { useI18n } from "../i18n";
import { useSession, useViewer } from "../session";
import { Waiting } from "./Waiting";

// An explicit switch instead of the generated enum's reverse mapping, so the
// text on the page does not depend on how the enum is emitted.
function label(status: ServingStatus): string {
  switch (status) {
    case ServingStatus.SERVING:
      return "SERVING";
    case ServingStatus.NOT_SERVING:
      return "NOT_SERVING";
    default:
      return "UNKNOWN";
  }
}

// The health line is not translated (spec 02, "Languages").
function HealthStatus() {
  const { data, isPending, isError } = useQuery(HealthService.method.check);
  if (isPending) {
    return <p>Checking…</p>;
  }
  if (isError) {
    // The error detail is not rendered: the page shows that the check failed,
    // not why.
    return <p>Health check failed</p>;
  }
  return (
    <>
      <p>Service: {label(data.status)}</p>
      <p>Database: {label(data.database)}</p>
    </>
  );
}

function Membership() {
  const { t } = useI18n();
  const viewer = useViewer();
  const active = viewer?.memberships.find(
    (membership) => membership.familyId === viewer.activeFamilyId,
  );
  if (!active) {
    return null;
  }
  return (
    <section>
      <h2>{t.greeting(active.displayName)}</h2>
      <p>{t.family(active.familyName)}</p>
    </section>
  );
}

// The way in without a session, and to an invitation that waits.
function Actions() {
  const { t } = useI18n();
  const { viewer, isPending, failed } = useSession();
  const queryClient = useQueryClient();
  const options = useQuery(AuthService.method.getSignInOptions);
  if (failed) {
    return <Waiting failed retry={() => queryClient.resetQueries()} />;
  }
  if (isPending) {
    return null;
  }
  if (!viewer) {
    return (
      <p>
        <Link to="/sign-in">{t.signIn}</Link>
      </p>
    );
  }
  return options.data?.invitationPending ? (
    <p>
      <Link to="/join">{t.pendingInvitation}</Link>
    </p>
  ) : null;
}

export function Home() {
  return (
    <>
      <Membership />
      <Actions />
      <footer>
        <HealthStatus />
      </footer>
    </>
  );
}
