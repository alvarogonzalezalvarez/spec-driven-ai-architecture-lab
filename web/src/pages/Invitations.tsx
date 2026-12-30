import { timestampDate } from "@bufbuild/protobuf/wkt";
import { Code } from "@connectrpc/connect";
import {
  callUnaryMethod,
  createConnectQueryKey,
  useTransport,
} from "@connectrpc/connect-query";
import {
  useIsFetching,
  useMutation,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";
import { type FormEvent, useEffect, useState } from "react";
import { type Membership, Role } from "../gen/giftlist/auth/v1/auth_pb";
import {
  FamilyService,
  type Invitation,
} from "../gen/giftlist/family/v1/family_pb";
import { useI18n } from "../i18n";
import { viewerKey } from "../session";
import { failedWith } from "./CodeForm";
import { useBusy } from "./useBusy";
import { Waiting } from "./Waiting";

export const invitationsKey = createConnectQueryKey({
  schema: FamilyService.method.listInvitations,
  cardinality: "finite",
});

// The invitations of the active family, for its admins after a fresh login
// (spec 02, AC-59). The link of a new one is shown by the page, which outlives
// this section.
export function Invitations({
  active,
  creating,
  onRevoking,
  onSwitched,
}: {
  active: Membership;
  onRevoking: () => void;
  // A revoke did nothing: the session is in another family.
  onSwitched: () => void;
  creating: {
    create: (role: Role, label: string, done: () => void) => void;
    error: Error | null;
  };
}) {
  const { t, language } = useI18n();
  const queryClient = useQueryClient();
  const transport = useTransport();
  const busy = useBusy();
  const [role, setRole] = useState(Role.MEMBER);
  const [label, setLabel] = useState("");

  // Whether the session still holds this family: only its members have the
  // caller's member ID.
  const stillHere = async (signal?: AbortSignal) => {
    const { members } = await callUnaryMethod(
      transport,
      FamilyService.method.listMembers,
      {},
      { signal },
    );
    return members.some((m) => m.memberId === active.memberId);
  };

  const list = useQuery({
    queryKey: [...invitationsKey, active.familyId],
    queryFn: async ({ signal }) => {
      const { invitations } = await callUnaryMethod(
        transport,
        FamilyService.method.listInvitations,
        {},
        { signal },
      );
      // The answer is for the family the session holds, which another tab may
      // have switched: asked next, the members say which one that is.
      return (await stillHere(signal)) ? invitations : null;
    },
  });
  // The session stopped being fresh, ended or is in another family: asking again
  // who the caller is puts the page right.
  const outdated =
    list.data === null ||
    failedWith(list.error, Code.FailedPrecondition) ||
    failedWith(list.error, Code.PermissionDenied) ||
    failedWith(list.error, Code.Unauthenticated);
  useEffect(() => {
    if (outdated) {
      void queryClient.invalidateQueries({ queryKey: viewerKey });
    }
  }, [outdated, queryClient]);

  const asking = useIsFetching({ queryKey: viewerKey }) > 0;
  const retry = () => {
    void queryClient.invalidateQueries({ queryKey: viewerKey });
    void list.refetch();
  };
  const revoke = useMutation({
    // Whether it was revoked, or was already gone, which is what was asked for.
    mutationFn: async (invitationId: string) => {
      try {
        await callUnaryMethod(
          transport,
          FamilyService.method.revokeInvitation,
          { invitationId },
        );
      } catch (error) {
        // NotFound is also the answer for one of another family.
        if (failedWith(error as Error, Code.NotFound)) {
          return await stillHere();
        }
        throw error;
      }
      return true;
    },
    onSuccess: (here) => {
      if (!here) {
        onSwitched();
      }
    },
    onSettled: () => queryClient.invalidateQueries(),
  });

  const submit = (event: FormEvent) => {
    event.preventDefault();
    revoke.reset();
    onRevoking();
    creating.create(role, label, () => setLabel(""));
  };
  const dates = new Intl.DateTimeFormat(language, {
    dateStyle: "medium",
    timeStyle: "short",
  });
  const date = (value: Invitation["createdAt"]) =>
    value ? dates.format(timestampDate(value)) : "";

  return (
    <section className="stack">
      <h3>{t.invitations}</h3>
      <form onSubmit={submit}>
        <label className="stack">
          {t.inviteRole}
          <select
            value={role}
            onChange={(event) => setRole(Number(event.target.value) as Role)}
          >
            <option value={Role.MEMBER}>{t.inviteAsMember}</option>
            <option value={Role.ADMIN}>{t.inviteAsAdmin}</option>
          </select>
        </label>
        <label className="stack">
          {t.inviteLabel}
          <input
            maxLength={80}
            value={label}
            onChange={(event) => setLabel(event.target.value)}
          />
        </label>
        <button type="submit" disabled={busy}>
          {t.createInvitation}
        </button>
        {creating.error &&
          !failedWith(creating.error, Code.FailedPrecondition) && (
            <p role="alert">
              {failedWith(creating.error, Code.InvalidArgument)
                ? t.invalidLabel
                : t.requestFailed}
            </p>
          )}
      </form>
      {list.data ? (
        <>
          {list.data.length === 0 && <p>{t.noInvitations}</p>}
          <ul className="entries">
            {list.data.map((invitation) => (
              <li key={invitation.invitationId} className="stack">
                <strong id={`invitation-${invitation.invitationId}`}>
                  {invitation.label || t.noLabel}
                </strong>
                <span>
                  {invitation.role === Role.ADMIN ? t.roleAdmin : t.roleMember}
                </span>
                <span id={`created-${invitation.invitationId}`}>
                  {t.createdAt(date(invitation.createdAt))}
                </span>
                <span>{t.expiresAt(date(invitation.expiresAt))}</span>
                <button
                  type="button"
                  disabled={busy}
                  aria-describedby={`invitation-${invitation.invitationId} created-${invitation.invitationId}`}
                  onClick={() => {
                    onRevoking();
                    revoke.mutate(invitation.invitationId);
                  }}
                >
                  {t.revoke}
                </button>
              </li>
            ))}
          </ul>
        </>
      ) : (
        <Waiting
          failed={list.isError || (list.data === null && !asking)}
          retry={retry}
        />
      )}
      {revoke.isError && <p role="alert">{t.requestFailed}</p>}
    </section>
  );
}
