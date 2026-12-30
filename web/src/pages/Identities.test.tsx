import { create } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, type ServiceImpl } from "@connectrpc/connect";
import { cleanup, fireEvent, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import {
  type AuthService,
  CodePurpose,
  GetSignInOptionsResponseSchema,
  GetViewerResponseSchema,
  IdentitySchema,
  Provider,
} from "../gen/giftlist/auth/v1/auth_pb";
import { renderAt, viewer } from "../testing";

afterEach(() => {
  cleanup();
  window.localStorage.clear();
});

const at = timestampFromDate(new Date("2026-03-01T10:00:00Z"));

// Messages of their own: create() keeps the viewer's fields as it is given them.
function identity(provider: Provider, address: string) {
  return create(IdentitySchema, { provider, email: address });
}

const email = identity(Provider.EMAIL, "ann@example.com");
const google = identity(Provider.GOOGLE, "ann@gmail.example");

// A server whose account the handlers change.
function server(
  identities = [email],
  { fresh = true, webview = false, googleEnabled = true } = {},
) {
  const state = { fresh, identities, pending: "", waits: false };
  const handlers = {
    getViewer: () =>
      create(GetViewerResponseSchema, {
        ...viewer(),
        address: "ann@example.com",
        identities: state.identities,
        freshUntil: state.fresh ? at : undefined,
        pendingCodePurpose: state.pending
          ? CodePurpose.ADD_EMAIL
          : state.waits
            ? CodePurpose.FRESH_LOGIN
            : CodePurpose.UNSPECIFIED,
        pendingCodeAddress:
          state.pending || (state.waits ? "ann@example.com" : ""),
      }),
    getSignInOptions: vi.fn(() =>
      create(GetSignInOptionsResponseSchema, {
        googleEnabled,
        embeddedWebview: webview,
      }),
    ),
    startFreshLogin: () => {
      state.waits = true;
      return {};
    },
    verifyFreshLogin: () => {
      state.waits = false;
      state.fresh = true;
      return {};
    },
    listSessions: () => ({ sessions: [] }),
    startAddEmail: vi.fn((request: { address: string }) => {
      state.pending = request.address;
      return {};
    }),
    verifyAddEmail: vi.fn((_: { code: string }) => {
      state.identities = [
        identity(Provider.EMAIL, state.pending),
        ...state.identities.filter((i) => i.provider !== Provider.EMAIL),
      ];
      state.pending = "";
      return {};
    }),
    unlinkIdentity: vi.fn((request: { provider: Provider }) => {
      state.identities = state.identities.filter(
        (i) => i.provider !== request.provider,
      );
      return {};
    }),
    startGoogleLink: vi.fn(() => ({
      authorizationUrl: "https://idp.example.test/auth",
    })),
    endOtherSessions: vi.fn(() => ({})),
  } satisfies Partial<ServiceImpl<typeof AuthService>>;
  return { state, handlers };
}

function press(name: string) {
  fireEvent.click(screen.getByRole("button", { name }));
}

function type(label: string, value: string) {
  fireEvent.change(screen.getByLabelText(label), { target: { value } });
}

const offer = /Do you want to end your other sessions/;

// Waits until nothing is on its way, so that the next press counts.
async function ready(name: string) {
  await waitFor(() =>
    expect(screen.getByRole("button", { name })).toHaveProperty(
      "disabled",
      false,
    ),
  );
}

describe("identities", () => {
  it("02AC53 adds an address with its code, then offers to end the others", async () => {
    const { handlers } = server([google]);
    renderAt("/account", handlers);
    await screen.findByText("ann@gmail.example");
    expect(screen.queryByText(offer)).toBeNull();

    type("Add an email address", "new@example.com");
    press("Email a code to that address");
    await screen.findByLabelText("8-digit code");
    expect(handlers.startAddEmail.mock.calls[0]?.[0].address).toBe(
      "new@example.com",
    );

    await ready("Check the code");
    type("8-digit code", "12345678");
    press("Check the code");

    expect(await screen.findByText("new@example.com")).toBeTruthy();
    expect(screen.getByText(offer)).toBeTruthy();
    await ready("Yes, end them");
    press("Yes, end them");
    expect(
      await screen.findByText("Your other sessions have ended."),
    ).toBeTruthy();
    expect(handlers.endOtherSessions).toHaveBeenCalledOnce();
  });

  it("02AC67 shows the add-email code that waits after a reload", async () => {
    const { state, handlers } = server();
    state.pending = "new@example.com";
    renderAt("/account", handlers);

    expect(await screen.findByLabelText("8-digit code")).toBeTruthy();
    expect(screen.getByText(/we have sent one/).textContent).toContain(
      "new@example.com",
    );
    press("Use another email");
    expect(screen.getByLabelText("Change the email address")).toBeTruthy();
  });

  it("02AC54 says that the address belongs to another account", async () => {
    const { state, handlers } = server();
    state.pending = "taken@example.com";
    handlers.verifyAddEmail.mockImplementation(() => {
      state.pending = "";
      throw new ConnectError("taken", Code.AlreadyExists);
    });
    renderAt("/account", handlers);
    await screen.findByLabelText("8-digit code");

    type("8-digit code", "12345678");
    press("Check the code");

    expect(
      await screen.findByText("That address belongs to another account."),
    ).toBeTruthy();
    await waitFor(() =>
      expect(screen.queryByLabelText("8-digit code")).toBeNull(),
    );
    expect(screen.queryByText(offer)).toBeNull();
  });

  it("02AC56 cannot unlink what the account needs", async () => {
    const { handlers } = server([email, identity(Provider.GOOGLE, "")]);
    renderAt("/account", handlers);
    await screen.findByText("No verified address");

    const [emailUnlink, googleUnlink] = screen.getAllByRole("button", {
      name: "Unlink",
    });
    expect(emailUnlink).toHaveProperty("disabled", true);
    expect(googleUnlink).toHaveProperty("disabled", false);
  });

  it("02AC57 unlinks and offers to end the other sessions", async () => {
    const { handlers } = server([email, google]);
    renderAt("/account", handlers);
    await screen.findByText("ann@gmail.example");

    const googleUnlink = screen.getAllByRole("button", { name: "Unlink" })[1];
    fireEvent.click(googleUnlink as HTMLElement);

    expect(await screen.findByText(offer)).toBeTruthy();
    expect(handlers.unlinkIdentity.mock.calls[0]?.[0].provider).toBe(
      Provider.GOOGLE,
    );
    press("No, keep them");
    expect(screen.queryByText(offer)).toBeNull();
    expect(handlers.endOtherSessions).not.toHaveBeenCalled();
  });

  it("02AC55 goes to Google to link", async () => {
    const { handlers } = server();
    const { assign } = renderAt("/account", handlers);

    press(
      (await screen.findByRole("button", { name: "Link Google" }))
        .textContent ?? "",
    );

    await waitFor(() =>
      expect(assign).toHaveBeenCalledWith("https://idp.example.test/auth"),
    );
  });

  it.each([
    { name: "in a webview", options: { webview: true } },
    { name: "without Google", options: { googleEnabled: false } },
  ])("02AC44 offers no link $name", async ({ options }) => {
    const { handlers } = server([email], options);
    const { queryClient } = renderAt("/account", handlers);

    await screen.findByText("ann@example.com");
    // The button waits for this answer: before it, its absence says nothing.
    await waitFor(() => expect(handlers.getSignInOptions).toHaveBeenCalled());
    await waitFor(() => expect(queryClient.isFetching()).toBe(0));
    expect(screen.queryByRole("button", { name: "Link Google" })).toBeNull();
  });

  it("02AC57 offers to end the others after a link, once verified", async () => {
    const { handlers } = server([email, google], { fresh: false });
    const { history } = renderAt("/account?outcome=linked", handlers);

    expect(await screen.findByText("Google account linked.")).toBeTruthy();
    expect(screen.getByText(offer)).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Yes, end them" })).toBeNull();

    press("Email me a code");
    await screen.findByLabelText("8-digit code");
    await ready("Check the code");
    type("8-digit code", "12345678");
    press("Check the code");

    await screen.findByRole("button", { name: "Yes, end them" });
    await ready("Yes, end them");
    press("Yes, end them");

    expect(
      await screen.findByText("Your other sessions have ended."),
    ).toBeTruthy();
    expect(handlers.endOtherSessions).toHaveBeenCalledOnce();
    // A reload would not offer them again.
    await waitFor(() => expect(history.location.search).toBe(""));
  });

  it("02AC57 makes a new offer for each change", async () => {
    const { handlers } = server([email, google]);
    const { history } = renderAt("/account?outcome=linked", handlers);
    await screen.findByText("Google account linked.");

    await ready("Yes, end them");
    press("Yes, end them");
    await screen.findByText("Your other sessions have ended.");
    fireEvent.click(
      screen.getAllByRole("button", { name: "Unlink" })[1] as HTMLElement,
    );

    expect(await screen.findByText(offer)).toBeTruthy();
    expect(screen.queryByText("Your other sessions have ended.")).toBeNull();
    expect(document.activeElement?.textContent).toContain(
      "Do you want to end your other sessions?",
    );
    expect(history.location.search).toBe("");
  });

  it.each([
    { from: "linked", says: "Google account linked." },
    {
      from: "link_refused",
      says: "We could not link that Google account. Nothing has changed.",
    },
  ])(
    "02AC55 stops saying $from once something else changes",
    async ({ from, says }) => {
      const { handlers } = server([email, google]);
      renderAt(`/account?outcome=${from}`, handlers);
      await screen.findByText(says);
      await ready("Email a code to that address");

      type("Change the email address", "new@example.com");
      press("Email a code to that address");
      await screen.findByLabelText("8-digit code");
      await ready("Check the code");
      type("8-digit code", "12345678");
      press("Check the code");

      expect(await screen.findByText("new@example.com")).toBeTruthy();
      await waitFor(() => expect(screen.queryByText(says)).toBeNull());
    },
  );

  it("02AC57 offers nothing for the address they already had", async () => {
    const { state, handlers } = server();
    state.pending = "ann@example.com";
    const { queryClient } = renderAt("/account", handlers);
    await screen.findByLabelText("8-digit code");

    type("8-digit code", "12345678");
    press("Check the code");

    await waitFor(() =>
      expect(screen.queryByLabelText("8-digit code")).toBeNull(),
    );
    await waitFor(() => expect(queryClient.isFetching()).toBe(0));
    expect(handlers.verifyAddEmail).toHaveBeenCalledOnce();
    expect(screen.queryByText(offer)).toBeNull();
  });

  it("02AC57 offers it though a refresh showed the change first", async () => {
    const { state, handlers } = server();
    state.pending = "new@example.com";
    let answer = () => {};
    handlers.verifyAddEmail.mockImplementation(
      () =>
        new Promise((resolve) => {
          answer = () => resolve({});
        }),
    );
    const { queryClient } = renderAt("/account", handlers);
    await screen.findByLabelText("8-digit code");
    type("8-digit code", "12345678");
    press("Check the code");
    await waitFor(() => expect(handlers.verifyAddEmail).toHaveBeenCalled());

    // The address is already the identity's, and the code still waits.
    state.identities = [identity(Provider.EMAIL, "new@example.com")];
    await queryClient.refetchQueries();
    await screen.findByText("new@example.com");
    state.pending = "";
    answer();

    expect(await screen.findByText(offer)).toBeTruthy();
  });

  it("02AC55 offers to ask again whether linking is possible", async () => {
    const { handlers } = server();
    handlers.getSignInOptions.mockImplementationOnce(() => {
      throw new ConnectError("down", Code.Unavailable);
    });
    renderAt("/account", handlers);

    expect(await screen.findByRole("alert")).toBeTruthy();
    press("Retry");

    expect(
      await screen.findByRole("button", { name: "Link Google" }),
    ).toBeTruthy();
    expect(screen.queryByRole("alert")).toBeNull();
  });

  it("02AC56 takes an identity that was already gone as unlinked", async () => {
    const { state, handlers } = server([email, google]);
    handlers.unlinkIdentity.mockImplementationOnce(() => {
      state.identities = [email];
      throw new ConnectError("no such identity", Code.NotFound);
    });
    renderAt("/account", handlers);
    await screen.findByText("ann@gmail.example");

    fireEvent.click(
      screen.getAllByRole("button", { name: "Unlink" })[1] as HTMLElement,
    );

    await waitFor(() =>
      expect(screen.queryByText("ann@gmail.example")).toBeNull(),
    );
    expect(screen.queryByRole("alert")).toBeNull();
  });

  it("02AC57 asks to verify again if the session stops being fresh", async () => {
    const { state, handlers } = server([email, google]);
    handlers.endOtherSessions.mockImplementationOnce(() => {
      state.fresh = false;
      throw new ConnectError("verify", Code.FailedPrecondition);
    });
    renderAt("/account?outcome=linked", handlers);
    await screen.findByText("ann@gmail.example");
    await ready("Yes, end them");

    press("Yes, end them");

    expect(
      await screen.findByText("To end them, first confirm that it is you."),
    ).toBeTruthy();
    expect(screen.queryByRole("alert")).toBeNull();
  });

  it("02AC55 says that a link was refused", async () => {
    const { handlers } = server();
    renderAt("/account?outcome=link_refused", handlers);

    expect((await screen.findByRole("alert")).textContent).toContain(
      "Nothing has changed",
    );
    expect(screen.queryByText(offer)).toBeNull();
  });
});
