import { create } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, type ServiceImpl } from "@connectrpc/connect";
import { cleanup, fireEvent, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import {
  type AuthService,
  GetViewerResponseSchema,
  Role,
} from "../gen/giftlist/auth/v1/auth_pb";
import {
  type FamilyService,
  InvitationSchema,
} from "../gen/giftlist/family/v1/family_pb";
import { renderAt, signedOut } from "../testing";

afterEach(() => {
  cleanup();
  window.localStorage.clear();
});

const at = timestampFromDate(new Date("2026-03-01T10:00:00Z"));
const link = "https://app.example/invite/secret";

function invitation(invitationId: string, label: string) {
  return create(InvitationSchema, {
    invitationId,
    label,
    role: Role.MEMBER,
    createdAt: at,
    expiresAt: at,
  });
}

function server({ role = Role.ADMIN, fresh = true } = {}) {
  const state = {
    signedIn: true,
    fresh,
    // The family whose invitations and members the session would answer with.
    member: "member-1",
    invitations: [invitation("i-1", "Aunt May")],
  };
  const auth = {
    getViewer: () =>
      state.signedIn
        ? create(GetViewerResponseSchema, {
            activeFamilyId: "family-1",
            address: "ann@example.com",
            freshUntil: state.fresh ? at : undefined,
            memberships: [
              {
                familyId: "family-1",
                familyName: "The Lees",
                memberId: "member-1",
                role,
                displayName: "Ann",
              },
            ],
          })
        : signedOut(),
  } satisfies Partial<ServiceImpl<typeof AuthService>>;
  const family = {
    listMembers: vi.fn(() => ({
      members: [
        { memberId: state.member, displayName: "Ann", role },
        { memberId: "member-2", displayName: "Gil", role: Role.MEMBER },
      ],
    })),
    listInvitations: vi.fn(() => ({
      familyId: state.member === "member-1" ? "family-1" : "family-2",
      invitations: state.invitations,
    })),
    createInvitation: vi.fn((_: { role: Role; label: string }) => ({
      link,
      familyName: "The Lees",
    })),
    revokeInvitation: vi.fn((request: { invitationId: string }) => {
      state.invitations = state.invitations.filter(
        (i) => i.invitationId !== request.invitationId,
      );
      return {};
    }),
    endMemberSessions: vi.fn((request: { memberId: string }) => {
      if (request.memberId === "member-1") {
        state.signedIn = false;
      }
      return {};
    }),
  } satisfies Partial<ServiceImpl<typeof FamilyService>>;
  return { state, auth, family };
}

const press = (name: string, index = 0) => {
  const button = screen.getAllByRole("button", { name })[index];
  if (!button) {
    throw new Error(`no button ${index} named ${name}`);
  }
  fireEvent.click(button);
};

const type = (label: string, value: string) =>
  fireEvent.change(screen.getByLabelText(label), { target: { value } });

describe("family page, admin", () => {
  it("02AC59 shows a member nothing to manage", async () => {
    const { auth, family } = server({ role: Role.MEMBER });
    renderAt("/family", auth, family);
    await screen.findByText("Gil");
    expect(screen.queryByRole("heading", { name: "Invitations" })).toBeNull();
    expect(screen.queryByRole("button", { name: "Send code" })).toBeNull();
    expect(
      screen.queryByRole("button", { name: "End their sessions" }),
    ).toBeNull();
    expect(family.listInvitations).not.toHaveBeenCalled();
  });

  it("02AC59 asks an admin without a fresh session to confirm first", async () => {
    const { auth, family } = server({ fresh: false });
    renderAt("/family", auth, family);
    await screen.findByText(/To invite or to end sessions/);
    screen.getByRole("button", { name: "Email me a code" });
    expect(screen.queryByRole("heading", { name: "Invitations" })).toBeNull();
    expect(
      screen.queryByRole("button", { name: "End their sessions" }),
    ).toBeNull();
    expect(family.listInvitations).not.toHaveBeenCalled();
  });

  it("02AC59 creates an invitation and shows its link and family", async () => {
    const { auth, family } = server();
    renderAt("/family", auth, family);
    await screen.findByText("Aunt May");
    type("Joins as", String(Role.ADMIN));
    type("Who it is for (optional)", "Uncle Ben");
    press("Create invitation");
    await screen.findByText(/^Invitation to The Lees\./);
    expect(
      (screen.getByLabelText("Invitation link") as HTMLInputElement).value,
    ).toBe(link);
    expect(family.createInvitation.mock.calls[0]?.[0]).toMatchObject({
      role: Role.ADMIN,
      label: "Uncle Ben",
    });
  });

  it("02AC59 keeps the link when the session stops being fresh", async () => {
    const { state, auth, family } = server();
    family.createInvitation.mockImplementation(() => {
      state.fresh = false;
      return { link, familyName: "The Lees" };
    });
    renderAt("/family", auth, family);
    await screen.findByText("Aunt May");
    press("Create invitation");
    await screen.findByText(/To invite or to end sessions/);
    screen.getByLabelText("Invitation link");
  });

  it("02AC59 says why an invitation was not created", async () => {
    const { auth, family } = server();
    family.createInvitation.mockImplementation(() => {
      throw new ConnectError("no", Code.InvalidArgument);
    });
    renderAt("/family", auth, family);
    await screen.findByText("Aunt May");
    type("Who it is for (optional)", "x");
    press("Create invitation");
    await screen.findByText("That label is not valid: up to 80 characters.");
    expect(screen.queryByLabelText("Invitation link")).toBeNull();
  });

  it("02AC59 revokes a pending invitation", async () => {
    const { auth, family } = server();
    renderAt("/family", auth, family);
    await screen.findByText("Aunt May");
    press("Revoke");
    await screen.findByText("No pending invitations.");
    expect(family.revokeInvitation.mock.calls[0]?.[0]).toMatchObject({
      invitationId: "i-1",
    });
  });

  it("02AC59 takes an invitation that is already gone as revoked", async () => {
    const { state, auth, family } = server();
    family.revokeInvitation.mockImplementation(() => {
      state.invitations = [];
      throw new ConnectError("no", Code.NotFound);
    });
    renderAt("/family", auth, family);
    await screen.findByText("Aunt May");
    press("Revoke");
    await screen.findByText("No pending invitations.");
    // Once the mutation has settled, so that its error would show.
    await waitFor(() =>
      expect(
        screen
          .getByRole("button", { name: "Create invitation" })
          .hasAttribute("disabled"),
      ).toBe(false),
    );
    expect(screen.queryByRole("alert")).toBeNull();
  });

  it("02AC59 says so if the family changed elsewhere before a revoke", async () => {
    const { state, auth, family } = server();
    family.revokeInvitation.mockImplementation(() => {
      state.member = "member-9";
      throw new ConnectError("no", Code.NotFound);
    });
    renderAt("/family", auth, family);
    await screen.findByText("Aunt May");
    press("Revoke");
    await screen.findByText(/The invitation was not revoked/);
  });

  it("02AC59 keeps the link until another one, or until dismissed", async () => {
    const { auth, family } = server();
    renderAt("/family", auth, family);
    await screen.findByText("Aunt May");
    press("Create invitation");
    await screen.findByLabelText("Invitation link");

    family.createInvitation.mockImplementation(() => {
      throw new ConnectError("no", Code.Unavailable);
    });
    press("Create invitation");
    await screen.findByText("That did not work. Try again.");
    screen.getByLabelText("Invitation link");

    press("Done");
    expect(screen.queryByLabelText("Invitation link")).toBeNull();
  });

  it("02AC59 does not show the link to another user", async () => {
    const { auth, family } = server();
    const answer = auth.getViewer;
    let other = false;
    const { queryClient } = renderAt(
      "/family",
      {
        getViewer: () => {
          const viewer = answer();
          if (other) {
            const [membership] = viewer.memberships;
            if (membership) {
              membership.memberId = "member-7";
            }
          }
          return viewer;
        },
      },
      family,
    );
    await screen.findByText("Aunt May");
    press("Create invitation");
    await screen.findByLabelText("Invitation link");
    other = true;
    void queryClient.invalidateQueries();
    await waitFor(() =>
      expect(screen.queryByLabelText("Invitation link")).toBeNull(),
    );
  });

  // The other tab switched away and back around the request for the list.
  it("02AC59 judges a list by the family it names", async () => {
    const { state, auth, family } = server();
    family.listInvitations.mockImplementation(() => ({
      familyId: "family-2",
      invitations: state.invitations,
    }));
    renderAt("/family", auth, family);
    await screen.findByText("Gil");
    await screen.findByRole("button", { name: "Retry" });
    expect(screen.queryByText("Aunt May")).toBeNull();
  });

  it("02AC59 offers to ask again for a list of another family", async () => {
    const { state, auth, family } = server();
    state.member = "member-9";
    renderAt("/family", auth, family);
    await screen.findByRole("heading", { name: "Invitations" });
    await waitFor(() =>
      expect(screen.getAllByRole("button", { name: "Retry" })).toHaveLength(2),
    );
    // The other tab switched back.
    state.member = "member-1";
    press("Retry", 1);
    await screen.findByText("Aunt May");
  });

  it("02AC59 shows no invitations of a family switched to elsewhere", async () => {
    const { state, auth, family } = server();
    // The session holds another family: its members have other IDs.
    state.member = "member-9";
    renderAt("/family", auth, family);
    await screen.findByRole("heading", { name: "Invitations" });
    await waitFor(() => expect(family.listInvitations).toHaveBeenCalled());
    await screen.findAllByRole("alert");
    expect(screen.queryByText("Aunt May")).toBeNull();
  });

  it("02AC60 ends the sessions of a member", async () => {
    const { auth, family } = server();
    const { leave } = renderAt("/family", auth, family);
    await screen.findByText("Gil");
    press("End their sessions", 1);
    await screen.findByText("The sessions of Gil have ended.");
    expect(family.endMemberSessions.mock.calls[0]?.[0]).toMatchObject({
      memberId: "member-2",
    });
    expect(leave).not.toHaveBeenCalled();
  });

  it("02AC60 leaves when the admin ends their own", async () => {
    const { auth, family } = server();
    const { leave } = renderAt("/family", auth, family);
    await screen.findByText("Gil");
    press("End their sessions", 0);
    await waitFor(() => expect(leave).toHaveBeenCalled());
  });
});

// A fresh admin of two families.
function twoFamilies() {
  const state = { active: "family-1" };
  const of = (familyId: string, familyName: string, memberId: string) => ({
    familyId,
    familyName,
    memberId,
    role: Role.ADMIN,
    displayName: "Ann",
  });
  const data: Record<string, { member: string; other: string; label: string }> =
    {
      "family-1": { member: "member-1", other: "Gil", label: "Aunt May" },
      "family-2": { member: "member-9", other: "Dee", label: "Uncle Ben" },
    };
  const active = () => {
    const found = data[state.active];
    if (!found) {
      throw new Error("no family");
    }
    return found;
  };
  const auth = {
    getViewer: () =>
      create(GetViewerResponseSchema, {
        activeFamilyId: state.active,
        address: "ann@example.com",
        freshUntil: at,
        memberships: [
          of("family-1", "The Lees", "member-1"),
          of("family-2", "The Parks", "member-9"),
        ],
      }),
    switchFamily: (request: { familyId: string }) => {
      state.active = request.familyId;
      return {};
    },
  } satisfies Partial<ServiceImpl<typeof AuthService>>;
  const family = {
    listMembers: () => ({
      members: [
        { memberId: active().member, displayName: "Ann", role: Role.ADMIN },
        {
          memberId: `${active().member}-2`,
          displayName: active().other,
          role: Role.MEMBER,
        },
      ],
    }),
    listInvitations: () => ({
      familyId: state.active,
      invitations: [invitation("i-1", active().label)],
    }),
    createInvitation: () => {
      throw new ConnectError("no", Code.Unavailable);
    },
  } satisfies Partial<ServiceImpl<typeof FamilyService>>;
  return { state, auth, family };
}

describe("family page, admin of two families", () => {
  it("02AC68 shows nothing of the previous family after a switch", async () => {
    const { auth, family } = twoFamilies();
    const errors = vi.spyOn(console, "error");
    renderAt("/family", auth, family);
    await screen.findByText("Aunt May");
    await screen.findByText("Gil");
    press("Create invitation");
    await screen.findByText("That did not work. Try again.");

    press("The Parks");
    await screen.findByText("Uncle Ben");
    await screen.findByText("Dee");
    expect(screen.queryByText("Gil")).toBeNull();
    expect(screen.queryByText("Aunt May")).toBeNull();
    expect(screen.queryByText("That did not work. Try again.")).toBeNull();
    expect(
      screen.getAllByRole("button", { name: "End their sessions" }),
    ).toHaveLength(2);
    // React reports two siblings with one key there.
    expect(errors).not.toHaveBeenCalled();
    errors.mockRestore();
  });

  it("02AC59 shows the link of an invitation made in a family switched to elsewhere", async () => {
    const { state, auth, family } = twoFamilies();
    // The caller is answered before the lists, as over a network: the page
    // moves to the other family while the creation is still settling.
    let slow = 0;
    renderAt("/family", auth, {
      ...family,
      listMembers: async () => {
        await new Promise((resolve) => setTimeout(resolve, slow));
        return family.listMembers();
      },
      createInvitation: () => {
        state.active = "family-2";
        slow = 50;
        return { link, familyName: "The Parks" };
      },
    });
    await screen.findByText("Aunt May");
    press("Create invitation");
    await screen.findByText("Uncle Ben");
    await screen.findByText(/^Invitation to The Parks\./);
    screen.getByLabelText("Invitation link");
  });

  it("02AC68 drops the notice about a revoke when the family is switched", async () => {
    const { state, auth, family } = twoFamilies();
    renderAt("/family", auth, {
      ...family,
      revokeInvitation: () => {
        state.active = "family-2";
        throw new ConnectError("no", Code.NotFound);
      },
    });
    await screen.findByText("Aunt May");
    press("Revoke");
    await screen.findByText(/The invitation was not revoked/);
    await screen.findByText("Uncle Ben");
    press("The Lees");
    await screen.findByText("Aunt May");
    expect(screen.queryByText(/The invitation was not revoked/)).toBeNull();
  });
});
