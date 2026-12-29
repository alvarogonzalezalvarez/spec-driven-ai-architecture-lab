import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { Code, ConnectError } from "@connectrpc/connect";
import { cleanup, fireEvent, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import {
  GetSignInOptionsResponseSchema,
  Outcome,
  PendingStep,
} from "../gen/giftlist/auth/v1/auth_pb";
import { renderAt, viewer } from "../testing";

// jsdom prefers en-US.
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

type Options = MessageInitShape<typeof GetSignInOptionsResponseSchema>;

const path = "/invite/the-token";
const link = "https://gifts.example.test/invite/the-token";
const intentLink = "intent://gifts.example.test/invite/the-token#Intent;end";

const android: Options = {
  invitationPending: true,
  googleEnabled: true,
  embeddedWebview: true,
  openInBrowserUrl: link,
  androidIntentUrl: intentLink,
};

function answering(options: Options) {
  return {
    getSignInOptions: () => create(GetSignInOptionsResponseSchema, options),
  };
}

describe("02AC43 the token and the address bar", () => {
  it.each([
    {
      name: "someone new",
      options: { invitationPending: true },
      to: "/sign-in",
      text: /You have an invitation. Sign in/,
    },
    {
      name: "a dead link",
      options: {},
      to: "/sign-in",
      text: /We could not open the invitation/,
    },
    {
      name: "a proof that waits",
      options: {
        invitationPending: true,
        invitationFamilyName: "The Lees",
        pendingStep: PendingStep.JOIN,
      },
      to: "/join",
      text: "Join the The Lees family",
    },
  ])("02AC43 $name loses the token", async ({ options, to, text }) => {
    const { history } = renderAt(path, answering(options));

    await screen.findByText(text);
    expect(history.location.pathname).toBe(to);
    expect(history.location.href).not.toContain("the-token");
    // Replaced, so going back does not bring it back.
    expect(history.length).toBe(1);
  });

  it("02AC43 a member is offered to join", async () => {
    const { history } = renderAt(path, {
      ...answering({
        invitationPending: true,
        invitationFamilyName: "The Lees",
      }),
      getViewer: viewer,
    });

    await screen.findByText("Join the The Lees family");
    expect(history.location.pathname).toBe("/join");
  });

  it("02AC43 a webview keeps it", async () => {
    const { history, queryClient } = renderAt(path, answering(android));

    await screen.findByLabelText("Email address");
    await waitFor(() => expect(queryClient.isFetching()).toBe(0));
    expect(history.location.pathname).toBe(path);
  });

  it.each([
    {
      name: "a dead link",
      options: { invitationPending: false },
      signedIn: false,
      text: /We could not open the invitation/,
    },
    {
      name: "a dead link of a member",
      options: { invitationPending: false },
      signedIn: true,
      text: /We could not open the invitation/,
    },
    {
      name: "a member",
      options: { invitationFamilyName: "The Lees" },
      signedIn: true,
      text: "Join the The Lees family",
    },
    {
      name: "a proof that waits",
      options: {
        invitationFamilyName: "The Lees",
        pendingStep: PendingStep.JOIN,
      },
      signedIn: false,
      text: "Join the The Lees family",
    },
  ])(
    "02AC43 a webview keeps it for $name",
    async ({ options, signedIn, text }) => {
      const { history, queryClient } = renderAt(path, {
        ...answering({ ...android, ...options }),
        ...(signedIn ? { getViewer: viewer } : {}),
      });

      await screen.findByText(text);
      await waitFor(() => expect(queryClient.isFetching()).toBe(0));
      expect(history.location.pathname).toBe(path);
      expect(
        screen.getByRole("link", { name: "Open in browser" }),
      ).toBeDefined();
    },
  );

  it("02AC43 it stays until the server has answered", async () => {
    let down = true;
    const { history } = renderAt(path, {
      getSignInOptions: () => {
        if (down) {
          throw new ConnectError("down", Code.Unavailable);
        }
        return create(GetSignInOptionsResponseSchema, {
          invitationPending: true,
        });
      },
    });
    const retry = await screen.findByRole("button", { name: "Retry" });
    expect(history.location.pathname).toBe(path);

    down = false;
    fireEvent.click(retry);

    await screen.findByLabelText("Email address");
    expect(history.location.pathname).toBe("/sign-in");
  });
});

describe("02AC43 a webview keeps the token over what is done there", () => {
  // Answers that the actions change, as the server's would.
  function webview(initial: Options) {
    const state = { options: initial };
    const set = (options: Options) => {
      state.options = { ...android, ...options };
    };
    return {
      set,
      handlers: {
        getSignInOptions: () =>
          create(GetSignInOptionsResponseSchema, state.options),
        startEmailCode: () => {
          set({ codeAddress: "ann@example.com" });
          return {};
        },
        cancelPendingStep: () => {
          set({});
          return {};
        },
      },
    };
  }

  function press(name: string) {
    fireEvent.click(screen.getByRole("button", { name }));
  }

  function type(label: string, value: string) {
    fireEvent.change(screen.getByLabelText(label), { target: { value } });
  }

  it("02AC43 after a code that asks for Google, and past it", async () => {
    const { set, handlers } = webview(android);
    const { history } = renderAt(path, {
      ...handlers,
      verifyEmailCode: () => {
        set({});
        return { outcome: Outcome.USE_GOOGLE };
      },
    });
    await screen.findByLabelText("Email address");
    type("Email address", "ann@example.com");
    press("Email me a code");
    await screen.findByLabelText("8-digit code");
    type("8-digit code", "12345678");
    press("Check the code");

    await screen.findByText("This address signs in with Google.");
    expect(history.location.pathname).toBe(path);
    expect(screen.getByRole("link", { name: "Open in browser" })).toBeDefined();

    fireEvent.click(screen.getByRole("link", { name: "Use another email" }));

    await screen.findByLabelText("Email address");
    expect(history.location.pathname).toBe(path);
  });

  it.each([
    {
      name: "a link",
      options: {
        pendingStep: PendingStep.CONFIRM_LINK,
        codeAddress: "ann@example.com",
      },
    },
    {
      name: "a join",
      options: {
        invitationFamilyName: "The Lees",
        pendingStep: PendingStep.JOIN,
      },
    },
  ])("02AC43 after another account instead of $name", async ({ options }) => {
    const { handlers } = webview({ ...android, ...options });
    const { history } = renderAt(path, handlers);

    fireEvent.click(
      await screen.findByRole("button", { name: "Use another account" }),
    );

    await screen.findByText(/You have an invitation. Sign in/);
    expect(history.location.pathname).toBe(path);
  });

  it("02AC43 from the code to the family", async () => {
    const { set, handlers } = webview(android);
    let joined = false;
    const { history } = renderAt(path, {
      ...handlers,
      getViewer: () => {
        if (joined) {
          return viewer();
        }
        throw new ConnectError("no session", Code.Unauthenticated);
      },
      verifyEmailCode: () => {
        set({
          invitationFamilyName: "The Lees",
          pendingStep: PendingStep.JOIN,
        });
        return { outcome: Outcome.JOIN };
      },
      acceptInvitation: () => {
        joined = true;
        set({ invitationPending: false });
        return { outcome: Outcome.SIGNED_IN };
      },
    });
    await screen.findByLabelText("Email address");
    type("Email address", "ann@example.com");
    press("Email me a code");
    await screen.findByLabelText("8-digit code");
    type("8-digit code", "12345678");
    press("Check the code");

    await screen.findByLabelText("Your name in the family");
    expect(history.location.pathname).toBe(path);
    type("Your name in the family", "Ann");
    press("Join");

    await screen.findByText("Family: The Lees");
    expect(history.location.pathname).toBe("/");
  });

  it("02AC43 after a refused acceptance", async () => {
    const { handlers } = webview({
      ...android,
      invitationFamilyName: "The Lees",
      pendingStep: PendingStep.JOIN,
    });
    const { history } = renderAt(path, {
      ...handlers,
      acceptInvitation: () => ({ outcome: Outcome.USE_GOOGLE }),
    });
    await screen.findByLabelText("Your name in the family");
    type("Your name in the family", "Ann");

    press("Join");

    await screen.findByText("This address signs in with Google.");
    expect(history.location.pathname).toBe(path);
  });
});

describe("02AC44 in a webview", () => {
  it.each([path, "/sign-in"])(
    "02AC44 %s hides Google and carries the invitation",
    async (at) => {
      const writeText = vi.fn(async () => {});
      vi.stubGlobal("navigator", {
        language: "en-US",
        clipboard: { writeText },
      });
      renderAt(at, answering(android));

      const open = await screen.findByRole("link", { name: "Open in browser" });
      expect(open.getAttribute("href")).toBe(intentLink);
      const field = screen.getByLabelText("Link for the browser");
      expect((field as HTMLInputElement).value).toBe(link);
      expect(screen.getByLabelText("Email address")).toBeDefined();
      expect(
        screen.queryByRole("button", { name: "Continue with Google" }),
      ).toBeNull();

      fireEvent.click(screen.getByRole("button", { name: "Copy link" }));
      await screen.findByText("Link copied.");
      expect(writeText).toHaveBeenCalledWith(link);
    },
  );

  it("02AC44 without an intent link it says how to open the browser", async () => {
    vi.stubGlobal("navigator", {
      language: "en-US",
      clipboard: {
        writeText: async () => {
          throw new Error("denied");
        },
      },
    });
    renderAt(path, answering({ ...android, androidIntentUrl: "" }));

    await screen.findByText(/Open the menu of this app/);
    expect(screen.queryByRole("link", { name: "Open in browser" })).toBeNull();

    fireEvent.click(screen.getByRole("button", { name: "Copy link" }));
    // Refused: the link stays to copy by hand.
    expect(screen.queryByText("Link copied.")).toBeNull();
    const field = screen.getByLabelText("Link for the browser");
    expect((field as HTMLInputElement).value).toBe(link);
  });
});
