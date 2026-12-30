import { Code } from "@connectrpc/connect";
import {
  callUnaryMethod,
  createConnectQueryKey,
  useMutation,
  useTransport,
} from "@connectrpc/connect-query";
import { useIsFetching, useQuery, useQueryClient } from "@tanstack/react-query";
import { Navigate } from "@tanstack/react-router";
import { useContext, useEffect, useState } from "react";
import { BrowserContext } from "../browser";
import {
  AuthService,
  type GetViewerResponse,
  Role,
} from "../gen/giftlist/auth/v1/auth_pb";
import { FamilyService } from "../gen/giftlist/family/v1/family_pb";
import { useI18n } from "../i18n";
import { useSession, viewerKey } from "../session";
import { failedWith } from "./CodeForm";
import { CopyLink } from "./CopyLink";
import { FreshLogin } from "./FreshLogin";
import { Invitations, invitationsKey } from "./Invitations";
import { Outdated } from "./Outdated";
import { useBusy } from "./useBusy";
import { Waiting } from "./Waiting";

const membersKey = createConnectQueryKey({
  schema: FamilyService.method.listMembers,
  cardinality: "finite",
});

// Only for a member of several families (spec 02, AC-68).
function FamilySwitcher({
  viewer,
  onSwitching,
}: {
  viewer: GetViewerResponse;
  // What the page says about the family it leaves goes with it.
  onSwitching: () => void;
}) {
  const { t } = useI18n();
  const queryClient = useQueryClient();
  const busy = useBusy();
  const switchFamily = useMutation(AuthService.method.switchFamily, {
    // Whatever the answer, the session may no longer be what the page shows.
    onSettled: () => {
      // Nothing of the previous family is kept or asked for again.
      queryClient.removeQueries({ queryKey: membersKey });
      queryClient.removeQueries({ queryKey: invitationsKey });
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
              onSwitching();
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

// What the members of a family see of each other (spec 02, AC-64). A fresh admin
// can also end the sessions of one (AC-60).
function Members({
  viewer,
  canEnd,
}: {
  viewer: GetViewerResponse;
  canEnd: boolean;
}) {
  const { t } = useI18n();
  const queryClient = useQueryClient();
  const { leave } = useContext(BrowserContext);
  const busy = useBusy();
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
  const signedOut = failedWith(list.error, Code.Unauthenticated);
  useEffect(() => {
    if (signedOut) {
      void queryClient.invalidateQueries({ queryKey: viewerKey });
    }
  }, [signedOut, queryClient]);

  const end = useMutation(FamilyService.method.endMemberSessions, {
    onSuccess: (_, { memberId }) => {
      // The caller's own sessions ended too.
      if (memberId === active?.memberId) {
        queryClient.clear();
        leave();
        return;
      }
      return queryClient.invalidateQueries();
    },
    onError: () => queryClient.invalidateQueries(),
  });
  const ended = list.data?.members.find(
    (member) => member.memberId === end.variables?.memberId,
  );

  return (
    <section className="stack">
      {active && <h3>{t.membersOf(active.familyName)}</h3>}
      {list.data && !other ? (
        <ul className="entries">
          {list.data.members.map((member) => (
            <li key={member.memberId} className="stack">
              <strong id={`member-${member.memberId}`}>
                {member.displayName}
              </strong>
              <span>
                {member.role === Role.ADMIN ? t.roleAdmin : t.roleMember}
              </span>
              {member.memberId === active?.memberId && <span>{t.you}</span>}
              {canEnd && (
                <button
                  type="button"
                  disabled={busy}
                  aria-describedby={`member-${member.memberId}`}
                  onClick={() => end.mutate({ memberId: member.memberId })}
                >
                  {t.endMemberSessions}
                </button>
              )}
            </li>
          ))}
        </ul>
      ) : (
        <Waiting failed={list.isError || (other && !asking)} retry={retry} />
      )}
      {end.isSuccess && ended && (
        <p role="status">{t.memberSessionsEnded(ended.displayName)}</p>
      )}
      {end.isError && !failedWith(end.error, Code.FailedPrecondition) && (
        <p role="alert">{t.requestFailed}</p>
      )}
    </section>
  );
}

export function Family() {
  const { t } = useI18n();
  const { viewer, isPending, failed, outdated } = useSession();
  const queryClient = useQueryClient();
  // Here, not in the section of the invitations: the link is shown only once,
  // and must stay if that section goes, as when the session stops being fresh.
  // The link of the last one created, with the member who created it: it goes
  // only when another takes its place, when dismissed, or for another user.
  const [created, setCreated] = useState<{
    link: string;
    familyName: string;
    by: string;
  }>();
  // A revoke that did nothing because the session is in another family.
  const [notRevoked, setNotRevoked] = useState(false);
  const create = useMutation(FamilyService.method.createInvitation, {
    onSettled: () => queryClient.invalidateQueries(),
  });
  // An error is about the form of the family it happened in.
  const { reset } = create;
  // biome-ignore lint/correctness/useExhaustiveDependencies: on each switch
  useEffect(() => {
    reset();
  }, [viewer?.activeFamilyId, reset]);
  if (failed) {
    return <Waiting failed retry={() => queryClient.resetQueries()} />;
  }
  if (isPending) {
    return <p>{t.loading}</p>;
  }
  if (!viewer) {
    return <Navigate to="/sign-in" replace />;
  }
  const active = viewer.memberships.find(
    (membership) => membership.familyId === viewer.activeFamilyId,
  );
  const admin = active?.role === Role.ADMIN;
  // The server says whether the session is fresh.
  const fresh = viewer.freshUntil !== undefined;
  const showLink =
    created !== undefined &&
    viewer.memberships.some((membership) => membership.memberId === created.by);
  return (
    <div className="stack">
      <h2>{t.familyTitle}</h2>
      {outdated && <Outdated />}
      {viewer.memberships.length > 1 && (
        <FamilySwitcher
          viewer={viewer}
          onSwitching={() => setNotRevoked(false)}
        />
      )}
      <Members
        key={`members-${viewer.activeFamilyId}`}
        viewer={viewer}
        canEnd={admin && fresh}
      />
      {showLink && (
        <div className="stack notice">
          <p role="status">{t.invitationFor(created.familyName)}</p>
          <CopyLink
            key={created.link}
            label={t.invitationLink}
            link={created.link}
          />
          <button type="button" onClick={() => setCreated(undefined)}>
            {t.done}
          </button>
        </div>
      )}
      {notRevoked && <p role="alert">{t.notRevoked}</p>}
      {admin &&
        (fresh ? (
          <Invitations
            key={`invitations-${viewer.activeFamilyId}`}
            active={active}
            onRevoking={() => setNotRevoked(false)}
            onSwitched={() => setNotRevoked(true)}
            creating={{
              // The promise, not a callback of mutate(): the form's family can
              // change before the answer, and resetting the mutation then
              // would drop the callback and with it the link.
              create: (role, label, done) =>
                void create.mutateAsync({ role, label }).then(
                  ({ link, familyName }) => {
                    setCreated({ link, familyName, by: active.memberId });
                    done();
                  },
                  // Shown from create.error.
                  () => {},
                ),
              error: create.error,
            }}
          />
        ) : (
          <FreshLogin viewer={viewer} intro={t.adminVerifyIntro} />
        ))}
    </div>
  );
}
