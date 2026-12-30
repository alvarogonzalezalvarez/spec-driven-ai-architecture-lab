import { create } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, type ServiceImpl } from "@connectrpc/connect";
import type { QueryClient } from "@tanstack/react-query";
import { cleanup, fireEvent, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, type Mock, vi } from "vitest";
import {
  type AuthService,
  CodePurpose,
  GetViewerResponseSchema,
  Locale,
  SessionSchema,
} from "../gen/giftlist/auth/v1/auth_pb";
import { renderAt, signedOut, viewer } from "../testing";

afterEach(() => {
  cleanup();
  window.localStorage.clear();
});

const at = timestampFromDate(new Date("2026-03-01T10:00:00Z"));

function session(id: string, userAgent: string, current = false) {
  return create(SessionSchema, {
    id,
    userAgent,
    current,
    createdAt: at,
    lastUsedAt: at,
  });
}

// A server whose session state the handlers change.
function server({ fresh = false, address = "ann@example.com" } = {}) {
  const state = {
    signedIn: true,
    fresh,
    address,
    pending: false,
    sessions: [session("s-1", "Firefox", true), session("s-2", "Safari")],
  };
  const handlers = {
    getViewer: () =>
      state.signedIn
        ? create(GetViewerResponseSchema, {
            ...viewer(),
            address: state.address,
            freshUntil: state.fresh ? at : undefined,
            pendingCodePurpose: state.pending
              ? CodePurpose.FRESH_LOGIN
              : CodePurpose.UNSPECIFIED,
            pendingCodeAddress: state.pending ? state.address : "",
          })
        : signedOut(),
    startFreshLogin: vi.fn((_: { locale: Locale }) => {
      state.pending = true;
      return {};
    }),
    verifyFreshLogin: vi.fn((request: { code: string }) => {
      if (request.code !== "12345678") {
        throw new ConnectError("no", Code.InvalidArgument);
      }
      state.fresh = true;
      state.pending = false;
      return {};
    }),
    getSignInOptions: () => ({}),
    listSessions: vi.fn(() => ({ sessions: state.sessions })),
    endSession: vi.fn((request: { sessionId: string }) => {
      state.sessions = state.sessions.filter((s) => s.id !== request.sessionId);
      return {};
    }),
    endOtherSessions: vi.fn(() => {
      state.sessions = state.sessions.filter((s) => s.current);
      return {};
    }),
    signOutEverywhere: vi.fn(() => ({})),
  } satisfies Partial<ServiceImpl<typeof AuthService>>;
  return { state, handlers };
}

const sendCode = { name: "Email me a code" };

function press(name: string, index = 0) {
  const button = screen.getAllByRole("button", { name })[index];
  if (!button) {
    throw new Error(`no button ${index} named ${name}`);
  }
  fireEvent.click(button);
}

// How many queries are cached each time the browser is told to leave.
function cacheAtLeave(leave: Mock, queryClient: QueryClient) {
  const sizes: number[] = [];
  leave.mockImplementation(() => {
    sizes.push(queryClient.getQueryCache().getAll().length);
  });
  return sizes;
}

function type(label: string, value: string) {
  fireEvent.change(screen.getByLabelText(label), { target: { value } });
}

describe("account", () => {
  it("02AC49 asks for a code before it shows anything of the account", async () => {
    const { handlers } = server();
    renderAt("/account", handlers);

    await screen.findByRole("button", sendCode);
    expect(handlers.listSessions).not.toHaveBeenCalled();
    expect(handlers.startFreshLogin).not.toHaveBeenCalled();

    press("Email me a code");
    await screen.findByLabelText("8-digit code");
    expect(handlers.startFreshLogin.mock.calls[0]?.[0].locale).toBe(Locale.EN);

    type("8-digit code", "00000000");
    press("Check the code");
    expect(
      await screen.findByText("The code is not valid or has expired."),
    ).toBeTruthy();

    type("8-digit code", " 12345678 ");
    press("Check the code");
    expect(await screen.findByText("Safari")).toBeTruthy();
    expect(screen.queryByLabelText("8-digit code")).toBeNull();
  });

  it("02AC67 shows the code that waits when it loads again", async () => {
    const { state, handlers } = server();
    state.pending = true;
    renderAt("/account", handlers);

    expect(await screen.findByLabelText("8-digit code")).toBeTruthy();
    expect(screen.getByText(/we have sent one/).textContent).toContain(
      "ann@example.com",
    );
    expect(handlers.startFreshLogin).not.toHaveBeenCalled();
  });

  it("02AC50 sends a person without a verified address to the operator", async () => {
    const { handlers } = server({ address: "" });
    renderAt("/account", handlers);

    expect(
      await screen.findByText(/has no verified email address/),
    ).toBeTruthy();
    expect(screen.queryByRole("button", sendCode)).toBeNull();
  });

  it("02AC58 lists the sessions and ends the one chosen", async () => {
    const { handlers } = server({ fresh: true });
    const { leave, queryClient } = renderAt("/account", handlers);

    await screen.findByText("Safari");
    expect(screen.getAllByText("This session")).toHaveLength(1);

    press("End", 1);
    await waitFor(() => expect(screen.queryByText("Safari")).toBeNull());
    expect(handlers.endSession.mock.calls[0]?.[0].sessionId).toBe("s-2");
    expect(leave).not.toHaveBeenCalled();

    const cached = cacheAtLeave(leave, queryClient);
    press("End");
    await waitFor(() => expect(leave).toHaveBeenCalled());
    expect(cached).toEqual([0]);
  });

  it("02AC58 ends the other sessions, or all of them", async () => {
    const { handlers } = server({ fresh: true });
    const { leave, queryClient } = renderAt("/account", handlers);
    await screen.findByText("Safari");

    press("End the other sessions");
    await waitFor(() => expect(screen.queryByText("Safari")).toBeNull());
    expect(screen.getByText("Firefox")).toBeTruthy();
    expect(leave).not.toHaveBeenCalled();

    const cached = cacheAtLeave(leave, queryClient);
    press("Sign out everywhere");
    await waitFor(() => expect(leave).toHaveBeenCalled());
    expect(cached).toEqual([0]);
    expect(handlers.signOutEverywhere).toHaveBeenCalledOnce();
  });

  it("02AC49 asks for a code again once the session stops being fresh", async () => {
    const { state, handlers } = server({ fresh: true });
    handlers.endOtherSessions.mockImplementation(() => {
      state.fresh = false;
      throw new ConnectError("verify", Code.FailedPrecondition);
    });
    renderAt("/account", handlers);
    await screen.findByText("Safari");

    press("End the other sessions");

    expect(await screen.findByRole("button", sendCode)).toBeTruthy();
    expect(screen.queryByText("Safari")).toBeNull();
  });

  it("02AC49 asks once more who the caller is when the list is refused", async () => {
    const { state, handlers } = server({ fresh: true });
    const answer = handlers.getViewer;
    let asked = 0;
    handlers.listSessions.mockImplementation(() => {
      state.fresh = false;
      throw new ConnectError("verify", Code.FailedPrecondition);
    });
    renderAt("/account", {
      ...handlers,
      // Slower than the refusal, as with a real server.
      getViewer: async () => {
        if (asked++ > 0) {
          await new Promise((resolve) => setTimeout(resolve, 50));
        }
        return answer();
      },
    });

    expect(await screen.findByRole("button", sendCode)).toBeTruthy();
    expect(handlers.listSessions).toHaveBeenCalledOnce();
    expect(asked).toBe(2);
  });

  it("offers to load the list again after a failure", async () => {
    const { handlers } = server({ fresh: true });
    handlers.listSessions.mockImplementationOnce(() => {
      throw new ConnectError("down", Code.Unavailable);
    });
    renderAt("/account", handlers);

    expect((await screen.findByRole("alert")).textContent).toContain(
      "did not work",
    );
    press("Retry");

    expect(await screen.findByText("Safari")).toBeTruthy();
  });

  it("02AC58 says that ending failed, until something else is done", async () => {
    const { handlers } = server({ fresh: true });
    handlers.endSession.mockImplementationOnce(() => {
      throw new ConnectError("down", Code.Unavailable);
    });
    handlers.signOutEverywhere.mockImplementationOnce(() => {
      throw new ConnectError("down", Code.Unavailable);
    });
    const { leave } = renderAt("/account", handlers);
    await screen.findByText("Safari");

    press("End", 1);
    expect(await screen.findByRole("alert")).toBeTruthy();
    press("End the other sessions");
    await waitFor(() => expect(screen.queryByRole("alert")).toBeNull());

    await waitFor(() =>
      expect(
        screen.getByRole("button", { name: "Sign out everywhere" }),
      ).toHaveProperty("disabled", false),
    );
    press("Sign out everywhere");
    expect(await screen.findByRole("alert")).toBeTruthy();
    expect(leave).not.toHaveBeenCalled();
  });

  it("02AC58 takes a session that was already gone as ended", async () => {
    const { state, handlers } = server({ fresh: true });
    handlers.endSession.mockImplementationOnce(() => {
      state.sessions = state.sessions.filter((s) => s.current);
      throw new ConnectError("no such session", Code.NotFound);
    });
    renderAt("/account", handlers);
    await screen.findByText("Safari");

    press("End", 1);

    await waitFor(() => expect(screen.queryByText("Safari")).toBeNull());
    expect(screen.queryByRole("alert")).toBeNull();
  });

  it("leaves for the sign-in page once the session has ended", async () => {
    const { state, handlers } = server({ fresh: true });
    handlers.endOtherSessions.mockImplementation(() => {
      state.signedIn = false;
      throw new ConnectError("sign in", Code.Unauthenticated);
    });
    const { history } = renderAt("/account", {
      ...handlers,
      getSignInOptions: () => ({}),
    });
    await screen.findByText("Safari");

    press("End the other sessions");

    await waitFor(() => expect(history.location.pathname).toBe("/sign-in"));
    expect(screen.queryByText("Safari")).toBeNull();
  });

  it("02AC50 sends to the operator when a code is refused for that", async () => {
    const { handlers } = server();
    handlers.startFreshLogin.mockImplementation(() => {
      throw new ConnectError("no address", Code.FailedPrecondition);
    });
    renderAt("/account", handlers);
    await screen.findByRole("button", sendCode);

    press("Email me a code");

    expect(
      await screen.findByText(/has no verified email address/),
    ).toBeTruthy();
  });

  it("02AC48 shows the page and asks for the code in Spanish", async () => {
    window.localStorage.setItem("language", "es");
    const { handlers } = server();
    renderAt("/account", handlers);

    fireEvent.click(
      await screen.findByRole("button", { name: "Enviarme un código" }),
    );

    expect(await screen.findByLabelText("Código de 8 dígitos")).toBeTruthy();
    expect(screen.getByRole("heading", { name: "Tu cuenta" })).toBeTruthy();
    expect(handlers.startFreshLogin.mock.calls[0]?.[0].locale).toBe(Locale.ES);
  });

  it("02AC67 shows the code that was sent once the page can be updated", async () => {
    const { handlers } = server();
    const answer = handlers.getViewer;
    let asked = 0;
    renderAt("/account", {
      ...handlers,
      // The refresh after sending fails once.
      getViewer: () => {
        if (++asked === 2) {
          throw new ConnectError("down", Code.Unavailable);
        }
        return answer();
      },
    });
    await screen.findByRole("button", sendCode);

    press("Email me a code");
    expect((await screen.findByRole("alert")).textContent).toBe(
      "We could not update the page.",
    );
    press("Retry");

    expect(await screen.findByLabelText("8-digit code")).toBeTruthy();
    expect(screen.queryByRole("alert")).toBeNull();
    expect(handlers.startFreshLogin).toHaveBeenCalledOnce();
  });

  it("says that it is loading until it knows who the caller is", async () => {
    const { handlers } = server();
    renderAt("/account", {
      ...handlers,
      getViewer: () => new Promise<never>(() => {}),
    });

    expect(await screen.findByText("Loading…")).toBeTruthy();
  });

  it("keeps the failure while it asks again who the caller is", async () => {
    const getViewer = vi
      .fn()
      .mockImplementationOnce(() => {
        throw new ConnectError("down", Code.Unavailable);
      })
      .mockImplementation(() => new Promise<never>(() => {}));
    const { history, queryClient } = renderAt("/account", {
      getSignInOptions: () => ({}),
      getViewer,
    });
    await screen.findByRole("alert");

    // As when the window gets the focus again.
    void queryClient.refetchQueries();
    await waitFor(() => expect(getViewer).toHaveBeenCalledTimes(2));
    // The query client tells the page on a later tick.
    await new Promise((resolve) => setTimeout(resolve, 50));

    expect(history.location.pathname).toBe("/account");
    expect(screen.getByRole("button", { name: "Retry" })).toBeTruthy();
  });

  it("sends a browser without a session to the sign-in page", async () => {
    const { history } = renderAt("/account", {
      getSignInOptions: () => ({}),
    });

    await waitFor(() => expect(history.location.pathname).toBe("/sign-in"));
  });

  it("is a link away from the start page with a session", async () => {
    const { handlers } = server();
    const { history } = renderAt("/", {
      ...handlers,
      getSignInOptions: () => ({}),
    });

    fireEvent.click(await screen.findByRole("link", { name: "Account" }));

    await waitFor(() => expect(history.location.pathname).toBe("/account"));
  });
});
