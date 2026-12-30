import { timestampDate } from "@bufbuild/protobuf/wkt";
import { Code } from "@connectrpc/connect";
import { useMutation, useQuery } from "@connectrpc/connect-query";
import { useQueryClient } from "@tanstack/react-query";
import { useContext, useEffect } from "react";
import { BrowserContext } from "../browser";
import { AuthService, type Session } from "../gen/giftlist/auth/v1/auth_pb";
import { useI18n } from "../i18n";
import { viewerKey } from "../session";
import { failedWith } from "./CodeForm";
import { useBusy } from "./useBusy";
import { Waiting } from "./Waiting";

// The caller's own sessions, and ending them (spec 02, AC-58).
export function Sessions() {
  const { t, language } = useI18n();
  const queryClient = useQueryClient();
  const { leave } = useContext(BrowserContext);
  const busy = useBusy();
  const list = useQuery(AuthService.method.listSessions);

  // The session stopped being fresh, or ended: asking again who the caller is
  // puts the page right. Only that: asking for the list again would be refused
  // again, and would cancel the answer about the caller.
  const outdated =
    failedWith(list.error, Code.FailedPrecondition) ||
    failedWith(list.error, Code.Unauthenticated);
  useEffect(() => {
    if (outdated) {
      void queryClient.invalidateQueries({ queryKey: viewerKey });
    }
  }, [outdated, queryClient]);

  const refresh = () => queryClient.invalidateQueries();
  // This session ended too.
  const gone = () => {
    queryClient.clear();
    leave();
  };
  const current = list.data?.sessions.find((session) => session.current)?.id;
  // The callbacks are here, not in mutate(): they run even if the page changes
  // before the answer.
  const endOne = useMutation(AuthService.method.endSession, {
    onSuccess: (_, { sessionId }) =>
      sessionId === current ? gone() : refresh(),
    onError: refresh,
  });
  const endOthers = useMutation(AuthService.method.endOtherSessions, {
    onSettled: refresh,
  });
  const endAll = useMutation(AuthService.method.signOutEverywhere, {
    onSuccess: gone,
    onError: refresh,
  });
  // The message is about the last thing asked for.
  const forget = () => {
    endOne.reset();
    endOthers.reset();
    endAll.reset();
  };
  // One that was already gone is what was asked for.
  const failed =
    (endOne.isError && !failedWith(endOne.error, Code.NotFound)) ||
    endOthers.isError ||
    endAll.isError;

  const dates = new Intl.DateTimeFormat(language, {
    dateStyle: "medium",
    timeStyle: "short",
  });
  const date = (value: Session["createdAt"]) =>
    value ? dates.format(timestampDate(value)) : "";

  return (
    <section className="stack">
      <h3>{t.sessions}</h3>
      {list.data ? (
        <ul className="sessions">
          {list.data.sessions.map((session) => (
            <li key={session.id} className="stack">
              <strong id={`device-${session.id}`}>
                {session.userAgent || t.unknownDevice}
              </strong>
              {session.current && <span>{t.thisSession}</span>}
              <span id={`since-${session.id}`}>
                {t.signedInAt(date(session.createdAt))}
              </span>
              <span>{t.lastUsedAt(date(session.lastUsedAt))}</span>
              {/* The buttons have one name: what tells them apart is read
                  after it. */}
              <button
                type="button"
                disabled={busy}
                aria-describedby={`device-${session.id} since-${session.id}`}
                onClick={() => {
                  forget();
                  endOne.mutate({ sessionId: session.id });
                }}
              >
                {t.endSession}
              </button>
            </li>
          ))}
        </ul>
      ) : (
        <Waiting failed={list.isError} retry={() => list.refetch()} />
      )}
      <button
        type="button"
        disabled={busy}
        onClick={() => {
          forget();
          endOthers.mutate({});
        }}
      >
        {t.endOtherSessions}
      </button>
      <button
        type="button"
        disabled={busy}
        onClick={() => {
          forget();
          endAll.mutate({});
        }}
      >
        {t.signOutEverywhere}
      </button>
      {failed && <p role="alert">{t.requestFailed}</p>}
    </section>
  );
}
