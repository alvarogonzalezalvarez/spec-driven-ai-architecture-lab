import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { Code, ConnectError, type ServiceImpl } from "@connectrpc/connect";
import { cleanup, fireEvent, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import {
  type AuthService,
  GetSignInOptionsResponseSchema,
  Locale,
  Outcome,
  PendingStep,
} from "../gen/giftlist/auth/v1/auth_pb";
import { renderAt, signedOut, viewer } from "../testing";

// jsdom prefers en-US.
afterEach(() => {
  cleanup();
  window.localStorage.clear();
});

type Options = MessageInitShape<typeof GetSignInOptionsResponseSchema>;

// A server whose sign-in options and session the handlers of a test change.
function server(initial: Options = {}) {
  const state = {
    options: { googleEnabled: true, ...initial } as Options,
    signedIn: false,
  };
  const handlers = {
    getSignInOptions: () =>
      create(GetSignInOptionsResponseSchema, state.options),
    getViewer: () => (state.signedIn ? viewer() : signedOut()),
    startEmailCode: vi.fn((request: { address: string; locale: Locale }) => {
      state.options = {
        ...state.options,
        codeAddress: request.address || "ann@example.com",
      };
      return {};
    }),
    startGoogleLogin: vi.fn((_: { returnTo: string }) => ({
      authorizationUrl: "https://idp.example.test/auth",
    })),
    acceptInvitation: vi.fn((_: { displayName: string }) => {
      state.signedIn = true;
      state.options = { googleEnabled: true };
      return { outcome: Outcome.SIGNED_IN };
    }),
    rejectInvitation: vi.fn(() => {
      state.options = { googleEnabled: true };
      return {};
    }),
    cancelPendingStep: vi.fn(() => {
      state.options = {
        googleEnabled: true,
        invitationPending: state.options.invitationPending,
      };
      return {};
    }),
  } satisfies Partial<ServiceImpl<typeof AuthService>>;
  return { state, handlers };
}

const joining: Options = {
  invitationPending: true,
  invitationFamilyName: "The Lees",
  pendingStep: PendingStep.JOIN,
  suggestedName: "Ann Lee",
};

const linking: Options = { pendingStep: PendingStep.CONFIRM_LINK };

const google = { name: "Continue with Google" };
const sendCode = { name: "Email me a code" };

function type(label: string, value: string) {
  fireEvent.change(screen.getByLabelText(label), { target: { value } });
}

function press(name: string) {
  fireEvent.click(screen.getByRole("button", { name }));
}

describe("02AC42 nothing starts by itself", () => {
  it.each([
    { path: "/sign-in", options: {} },
    { path: "/sign-in?outcome=failed", options: {} },
    { path: "/sign-in", options: linking },
    { path: "/join", options: joining },
  ])(
    "02AC42 loading $path sends and redirects nothing",
    async ({ path, options }) => {
      const { handlers } = server(options);
      const { queryClient, assign } = renderAt(path, handlers);

      await screen.findByRole("heading", { level: 1 });
      await waitFor(() => expect(queryClient.isFetching()).toBe(0));
      expect(handlers.startEmailCode).not.toHaveBeenCalled();
      expect(handlers.startGoogleLogin).not.toHaveBeenCalled();
      expect(handlers.acceptInvitation).not.toHaveBeenCalled();
      expect(assign).not.toHaveBeenCalled();
    },
  );

  it.each([
    { invitationPending: false, returnTo: "/" },
    { invitationPending: true, returnTo: "/join" },
  ])(
    "02AC42 the button goes to Google and back to $returnTo",
    async ({ invitationPending, returnTo }) => {
      const { handlers } = server({ invitationPending });
      const { assign } = renderAt("/sign-in", handlers);

      fireEvent.click(await screen.findByRole("button", google));

      await waitFor(() =>
        expect(assign).toHaveBeenCalledWith("https://idp.example.test/auth"),
      );
      expect(handlers.startGoogleLogin.mock.calls[0]?.[0].returnTo).toBe(
        returnTo,
      );
    },
  );

  it("02AC44 a webview is not offered Google", async () => {
    const { handlers } = server({ embeddedWebview: true });
    renderAt("/sign-in", handlers);

    await screen.findByRole("button", sendCode);
    expect(screen.queryByRole("button", google)).toBeNull();
  });
});

describe("02AC46 each outcome has its page and next action", () => {
  it.each([
    { name: "failed", text: /could not sign you in/, google: 1, email: 1 },
    {
      name: "ask_operator",
      text: /Ask whoever runs the app/,
      google: 1,
      email: 1,
    },
    {
      name: "ask_operator_or_code",
      text: /with an emailed code or ask/,
      google: 0,
      email: 1,
    },
    { name: "use_google", text: /signs in with Google/, google: 1, email: 0 },
    {
      name: "needs_invitation",
      text: /You need an invitation/,
      google: 1,
      email: 1,
    },
    {
      name: "email_unverified",
      text: /has not verified/,
      google: 0,
      email: 1,
    },
  ])("02AC46 $name", async (view) => {
    renderAt(`/sign-in?outcome=${view.name}`, server().handlers);

    expect(await screen.findByText(view.text)).toBeDefined();
    expect(screen.queryAllByRole("button", google)).toHaveLength(view.google);
    expect(screen.queryAllByRole("button", sendCode)).toHaveLength(view.email);
  });

  it("02AC46 signed_in goes to the start page", async () => {
    const { state, handlers } = server();
    state.signedIn = true;
    const { history } = renderAt("/sign-in?outcome=signed_in", handlers);

    await screen.findByText("Family: The Lees");
    expect(history.location.pathname).toBe("/");
  });

  it("02AC46 a session with an invitation is offered to join", async () => {
    const { state, handlers } = server({
      invitationPending: true,
      invitationFamilyName: "The Lees",
    });
    state.signedIn = true;
    const { history } = renderAt("/sign-in?outcome=signed_in", handlers);

    await screen.findByRole("heading", { name: "Join the The Lees family" });
    expect(history.location.pathname).toBe("/join");
  });

  it("02AC46 join asks for the name, prefilled", async () => {
    const { handlers } = server(joining);
    const { history } = renderAt("/sign-in?outcome=join", handlers);

    const name = await screen.findByLabelText("Your name in the family");
    expect((name as HTMLInputElement).value).toBe("Ann Lee");
    expect(history.location.pathname).toBe("/join");

    press("Join");
    await screen.findByText("Family: The Lees");
    expect(handlers.acceptInvitation.mock.calls[0]?.[0].displayName).toBe(
      "Ann Lee",
    );
  });

  it("02AC46 confirm_link mails a code to the proof's address", async () => {
    const { handlers } = server(linking);
    renderAt("/sign-in?outcome=confirm_link", handlers);

    await screen.findByText(/Confirm with an emailed code/);
    expect(screen.queryByLabelText("Email address")).toBeNull();
    press("Email me a code");

    await screen.findByLabelText("8-digit code");
    expect(handlers.startEmailCode.mock.calls[0]?.[0].address).toBe("");
  });
});

describe("02AC46 the emailed code", () => {
  it("02AC48 is asked for in the language of the page", async () => {
    const { handlers } = server();
    renderAt("/sign-in", handlers);
    await screen.findByRole("button", sendCode);

    type("Email address", "ann@example.com");
    press("Email me a code");
    await screen.findByLabelText("8-digit code");
    expect(handlers.startEmailCode.mock.calls[0]?.[0].locale).toBe(Locale.EN);

    press("ES");
    press("Enviar otro código");
    await waitFor(() =>
      expect(handlers.startEmailCode).toHaveBeenCalledTimes(2),
    );
    expect(handlers.startEmailCode.mock.calls[1]?.[0].locale).toBe(Locale.ES);
  });

  it("02AC46 repeats the address after a reload", async () => {
    renderAt("/sign-in", server({ codeAddress: "ann@example.com" }).handlers);

    await screen.findByText(/If ann@example.com can receive a code/);
    expect(screen.getByLabelText("8-digit code")).toBeDefined();
  });

  it.each([
    { joins: false, path: "/" },
    { joins: true, path: "/join" },
  ])("02AC46 a right code leads to $path", async ({ joins, path }) => {
    const { state, handlers } = server({ codeAddress: "ann@example.com" });
    const verifyEmailCode = () => {
      state.signedIn = true;
      state.options = {
        invitationPending: joins,
        invitationFamilyName: joins ? "The Lees" : "",
      };
      return { outcome: Outcome.SIGNED_IN };
    };
    const { history } = renderAt("/sign-in", {
      ...handlers,
      verifyEmailCode,
    });
    await screen.findByLabelText("8-digit code");

    type("8-digit code", "12345678");
    press("Check the code");

    await waitFor(() => expect(history.location.pathname).toBe(path));
    await screen.findByRole("button", { name: "Sign out" });
  });

  it("02AC46 another outcome of a code is named in the URL", async () => {
    const { handlers } = server({ codeAddress: "ann@example.com" });
    const { history } = renderAt("/sign-in", {
      ...handlers,
      verifyEmailCode: () => ({ outcome: Outcome.NEEDS_INVITATION }),
    });
    await screen.findByLabelText("8-digit code");

    type("8-digit code", "12345678");
    press("Check the code");

    await screen.findByText(/You need an invitation/);
    expect(history.location.search).toBe("?outcome=needs_invitation");
  });

  it("02AC46 a wrong code says so and can be typed again", async () => {
    const { handlers } = server({ codeAddress: "ann@example.com" });
    renderAt("/sign-in", {
      ...handlers,
      verifyEmailCode: () => {
        throw new ConnectError("no", Code.InvalidArgument);
      },
    });
    await screen.findByLabelText("8-digit code");

    type("8-digit code", "00000000");
    press("Check the code");

    await screen.findByText("The code is not valid or has expired.");
    expect(screen.getByLabelText("8-digit code")).toBeDefined();
  });
});

describe("02AC46 the pages hold what the person is doing", () => {
  it.each([
    { path: "/sign-in", options: {}, label: "Email address" },
    { path: "/join", options: joining, label: "Your name in the family" },
  ])(
    "02AC46 $path keeps what was typed over a refetch",
    async ({ path, options, label }) => {
      const { queryClient } = renderAt(path, server(options).handlers);
      await screen.findByLabelText(label);
      type(label, "typed");

      // What returning to the tab does.
      await queryClient.refetchQueries();

      expect((screen.getByLabelText(label) as HTMLInputElement).value).toBe(
        "typed",
      );
    },
  );

  it("02AC46 a link offers to mail a code over an earlier one", async () => {
    const { handlers } = server({
      ...linking,
      codeAddress: "other@example.com",
    });
    renderAt("/sign-in", handlers);

    fireEvent.click(await screen.findByRole("button", sendCode));

    await screen.findByText(/If ann@example.com can receive/);
    expect(handlers.startEmailCode).toHaveBeenCalledTimes(1);
  });

  it("02AC46 use_google leaves room to try another address", async () => {
    renderAt("/sign-in?outcome=use_google", server().handlers);

    fireEvent.click(
      await screen.findByRole("link", { name: "Use another email" }),
    );

    expect(await screen.findByLabelText("Email address")).toBeDefined();
  });

  it("02AC46 an unknown session is not treated as signed out", async () => {
    let down = true;
    const { handlers } = server();
    renderAt("/sign-in", {
      ...handlers,
      getViewer: () => {
        if (down) {
          throw new ConnectError("down", Code.Unavailable);
        }
        return signedOut();
      },
    });
    await screen.findByRole("button", { name: "Retry" });
    expect(screen.queryByLabelText("Email address")).toBeNull();

    down = false;
    press("Retry");

    expect(await screen.findByLabelText("Email address")).toBeDefined();
  });
});

describe("02AC65 one request at a time", () => {
  // An answer that waits until the test lets it go.
  function held() {
    let release = () => {};
    const wait = new Promise<void>((resolve) => {
      release = resolve;
    });
    return { wait, release };
  }

  function disabled(name: string) {
    return (screen.getByRole("button", { name }) as HTMLButtonElement).disabled;
  }

  const other = "Use another account";

  it.each([
    {
      first: "Check the code",
      locked: [other],
      rpc: "verifyEmailCode",
      path: "/sign-in",
      options: { ...linking, codeAddress: "ann@example.com" },
    },
    {
      first: other,
      locked: ["Check the code"],
      rpc: "cancelPendingStep",
      path: "/sign-in",
      options: { ...linking, codeAddress: "ann@example.com" },
    },
    {
      first: "Join",
      locked: ["Do not join", other],
      rpc: "acceptInvitation",
      path: "/join",
      options: joining,
    },
    {
      first: "Do not join",
      locked: ["Join", other],
      rpc: "rejectInvitation",
      path: "/join",
      options: joining,
    },
    {
      first: other,
      locked: ["Join", "Do not join"],
      rpc: "cancelPendingStep",
      path: "/join",
      options: joining,
    },
  ])(
    "02AC65 while $first is on its way, $locked wait",
    async ({ first, locked, rpc, path, options }) => {
      const gate = held();
      const { handlers } = server(options);
      renderAt(path, {
        ...handlers,
        [rpc]: async () => {
          await gate.wait;
          throw new ConnectError("down", Code.Unavailable);
        },
      });
      await screen.findByRole("button", { name: first });
      const code = screen.queryByLabelText("8-digit code");
      if (code) {
        fireEvent.change(code, { target: { value: "12345678" } });
      }

      press(first);

      await waitFor(() => expect(disabled(locked[0] as string)).toBe(true));
      for (const name of locked) {
        expect(disabled(name)).toBe(true);
      }
      gate.release();
      await waitFor(() => expect(disabled(locked[0] as string)).toBe(false));
    },
  );
});

describe("02AC65 signing out waits too", () => {
  it("02AC65 not while an acceptance is on its way", async () => {
    const { state, handlers } = server({ invitationPending: true });
    state.signedIn = true;
    renderAt("/join", {
      ...handlers,
      acceptInvitation: () => new Promise<never>(() => {}),
    });
    await screen.findByLabelText("Your name in the family");
    type("Your name in the family", "Ann");

    press("Join");

    const signOut = screen.getByRole("button", { name: "Sign out" });
    await waitFor(() =>
      expect((signOut as HTMLButtonElement).disabled).toBe(true),
    );
  });
});

describe("02AC46 an error goes away with what it was about", () => {
  it("02AC46 editing the code drops its message", async () => {
    const { handlers } = server({ codeAddress: "ann@example.com" });
    renderAt("/sign-in", {
      ...handlers,
      verifyEmailCode: () => {
        throw new ConnectError("bad", Code.InvalidArgument);
      },
    });
    await screen.findByLabelText("8-digit code");
    type("8-digit code", "00000000");
    press("Check the code");
    await screen.findByRole("alert");

    type("8-digit code", "0000000");

    await waitFor(() => expect(screen.queryByRole("alert")).toBeNull());
  });
});

describe("02AC65 using another account", () => {
  it.each([
    { path: "/sign-in", options: linking },
    { path: "/join", options: joining },
  ])("02AC65 from $path drops what waits", async ({ path, options }) => {
    const { handlers } = server(options);
    renderAt(path, handlers);

    fireEvent.click(
      await screen.findByRole("button", { name: "Use another account" }),
    );

    await screen.findByLabelText("Email address");
    expect(handlers.cancelPendingStep).toHaveBeenCalledTimes(1);
  });
});

describe("02AC46 joining", () => {
  it("02AC46 rejecting goes back to signing in", async () => {
    const { handlers } = server(joining);
    const { history } = renderAt("/join", handlers);

    fireEvent.click(await screen.findByRole("button", { name: "Do not join" }));

    await screen.findByLabelText("Email address");
    expect(history.location.pathname).toBe("/sign-in");
    expect(handlers.rejectInvitation).toHaveBeenCalledTimes(1);
  });

  it("02AC46 a member is told so and the invitation is forgotten", async () => {
    const { state, handlers } = server({
      invitationPending: true,
      invitationFamilyName: "The Lees",
    });
    state.signedIn = true;
    const { history } = renderAt("/join", {
      ...handlers,
      acceptInvitation: () => {
        throw new ConnectError("member", Code.AlreadyExists);
      },
    });
    await screen.findByLabelText("Your name in the family");

    type("Your name in the family", "Ann");
    press("Join");
    await screen.findByText("You are already in this family.");
    press("Continue");

    await screen.findByText("Family: The Lees");
    expect(history.location.pathname).toBe("/");
    expect(handlers.rejectInvitation).toHaveBeenCalledTimes(1);
  });

  it("02AC46 a refusal that keeps the proof is still shown", async () => {
    const { handlers } = server(joining);
    const { history } = renderAt("/join", {
      ...handlers,
      acceptInvitation: () => ({ outcome: Outcome.USE_GOOGLE }),
    });
    await screen.findByLabelText("Your name in the family");

    press("Join");

    await screen.findByText("This address signs in with Google.");
    expect(history.location.search).toBe("?outcome=use_google");
    expect(handlers.cancelPendingStep).toHaveBeenCalledTimes(1);
  });

  it("02AC46 a member whose invitation is gone is told so", async () => {
    const { state, handlers } = server({ invitationPending: true });
    state.signedIn = true;
    const { history } = renderAt("/join", {
      ...handlers,
      acceptInvitation: () => {
        state.options = {};
        return { outcome: Outcome.NEEDS_INVITATION };
      },
    });
    await screen.findByLabelText("Your name in the family");
    type("Your name in the family", "Ann");

    press("Join");
    await screen.findByText(/You need an invitation/);
    press("Continue");

    await screen.findByText("Family: The Lees");
    expect(history.location.pathname).toBe("/");
  });
});
