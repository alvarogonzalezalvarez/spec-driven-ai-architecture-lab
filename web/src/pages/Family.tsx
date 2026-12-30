import { Code } from "@connectrpc/connect";
import {
  callUnaryMethod,
  createConnectQueryKey,
  useMutation,
  useTransport,
} from "@connectrpc/connect-query";
import { useIsFetching, useQuery, useQueryClient } from "@tanstack/react-query";
import { Navigate } from "@tanstack/react-router";
import { useEffect } from "react";
import {
  AuthService,
  type GetViewerResponse,
  Role,
} from "../gen/giftlist/auth/v1/auth_pb";
import { FamilyService } from "../gen/giftlist/family/v1/family_pb";
import { useI18n } from "../i18n";
import { useSession, viewerKey } from "../session";
import { failedWith } from "./CodeForm";
import { Outdated } from "./Outdated";
import { useBusy } from "./useBusy";
import { Waiting } from "./Waiting";

const membersKey = createConnectQueryKey({
  schema: FamilyService.method.listMembers,
  cardinality: "finite",
});

// Only for a member of several families (spec 02, AC-68).
function FamilySwitcher({ viewer }: { viewer: GetViewerResponse }) {
  const { t } = useI18n();
  const queryClient = useQueryClient();
  const busy = useBusy();
  const switchFamily = useMutation(AuthService.method.switchFamily, {
    // Whatever the answer, the session may no longer be what the page shows.
    onSettled: () => {
      // Nothing of the previous family is kept or asked for again.
      queryClient.removeQueries({ queryKey: membersKey });
      return queryClient.invalidateQueries();
    },
  });
  return (
    <fieldset className="choices">
      <legend>{t.yourFamilies}</legend>
      {viewer.memberships.map((membership) => (
        <button
          key={membership.familyId}
          type="button"
          disabled={busy}
          aria-pressed={membership.familyId === viewer.activeFamilyId}
          onClick={() => {
            if (membership.familyId !== viewer.activeFamilyId) {
              switchFamily.mutate({ familyId: membership.familyId });
            }
          }}
        >
          {membership.familyName}
        </button>
      ))}
      {switchFamily.isError && <p role="alert">{t.requestFailed}</p>}
    </fieldset>
  );
}

// What the members of a family see of each other (spec 02, AC-64).
function Members({ viewer }: { viewer: GetViewerResponse }) {
  const { t } = useI18n();
  const queryClient = useQueryClient();
  const transport = useTransport();
  const active = viewer.memberships.find(
    (membership) => membership.familyId === viewer.activeFamilyId,
  );
  // The request names no family, so the key does.
  const list = useQuery({
    queryKey: [...membersKey, viewer.activeFamilyId],
    queryFn: ({ signal }) =>
      callUnaryMethod(
        transport,
        FamilyService.method.listMembers,
        {},
        { signal },
      ),
  });
  // The server answers for the family its session holds now, which another tab
  // may have switched. A member ID is of one family: a list without the
  // caller's is another family's and is not shown under this one's name.
  const other =
    active !== undefined &&
    list.data !== undefined &&
    !list.data.members.some((member) => member.memberId === active.memberId);
  const asking = useIsFetching({ queryKey: viewerKey }) > 0;
  useEffect(() => {
    if (other) {
      void queryClient.invalidateQueries({ queryKey: viewerKey });
    }
  }, [other, queryClient]);
  const retry = () => {
    void queryClient.invalidateQueries({ queryKey: viewerKey });
    void list.refetch();
  };

  // The session ended: asking again who the caller is puts the page right.
  const ended = failedWith(list.error, Code.Unauthenticated);
  useEffect(() => {
    if (ended) {
      void queryClient.invalidateQueries({ queryKey: viewerKey });
    }
  }, [ended, queryClient]);

  return (
    <section className="stack">
      {active && <h3>{t.membersOf(active.familyName)}</h3>}
      {list.data && !other ? (
        <ul className="entries">
          {list.data.members.map((member) => (
            <li key={member.memberId} className="stack">
              <strong>{member.displayName}</strong>
              <span>
                {member.role === Role.ADMIN ? t.roleAdmin : t.roleMember}
              </span>
              {member.memberId === active?.memberId && <span>{t.you}</span>}
            </li>
          ))}
        </ul>
      ) : (
        <Waiting failed={list.isError || (other && !asking)} retry={retry} />
      )}
    </section>
  );
}

export function Family() {
  const { t } = useI18n();
  const { viewer, isPending, failed, outdated } = useSession();
  const queryClient = useQueryClient();
  if (failed) {
    return <Waiting failed retry={() => queryClient.resetQueries()} />;
  }
  if (isPending) {
    return <p>{t.loading}</p>;
  }
  if (!viewer) {
    return <Navigate to="/sign-in" replace />;
  }
  return (
    <div className="stack">
      <h2>{t.familyTitle}</h2>
      {outdated && <Outdated />}
      {viewer.memberships.length > 1 && <FamilySwitcher viewer={viewer} />}
      <Members viewer={viewer} />
    </div>
  );
}
