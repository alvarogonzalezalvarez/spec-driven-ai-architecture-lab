import { create } from "@bufbuild/protobuf";
import { Code, ConnectError, type ServiceImpl } from "@connectrpc/connect";
import { cleanup, fireEvent, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import {
  type AuthService,
  GetViewerResponseSchema,
  Role,
} from "../gen/giftlist/auth/v1/auth_pb";
import type { FamilyService } from "../gen/giftlist/family/v1/family_pb";
import { renderAt, signedOut } from "../testing";

afterEach(() => {
  cleanup();
  window.localStorage.clear();
});

const lees = {
  familyId: "family-1",
  familyName: "The Lees",
  memberId: "member-1",
  role: Role.MEMBER,
  displayName: "Ann",
};
const parks = {
  familyId: "family-2",
  familyName: "The Parks",
  memberId: "member-9",
  role: Role.ADMIN,
  displayName: "Ann Park",
};

const members: Record<string, { memberId: string; displayName: string }[]> = {
  "family-1": [
    { memberId: "member-1", displayName: "Ann" },
    { memberId: "member-2", displayName: "Gil" },
  ],
  "family-2": [{ memberId: "member-9", displayName: "Ann Park" }],
};

// A server whose active family SwitchFamily changes.
function server(memberships = [lees, parks]) {
  const state = { signedIn: true, active: "family-1" };
  const auth = {
    getViewer: () =>
      state.signedIn
        ? create(GetViewerResponseSchema, {
            activeFamilyId: state.active,
            memberships,
          })
        : signedOut(),
    switchFamily: vi.fn((request: { familyId: string }) => {
      state.active = request.familyId;
      return {};
    }),
  } satisfies Partial<ServiceImpl<typeof AuthService>>;
  const family = {
    listMembers: vi.fn(() => ({
      members: (members[state.active] ?? []).map((member, i) => ({
        ...member,
        role: i === 0 ? Role.ADMIN : Role.MEMBER,
      })),
    })),
  } satisfies Partial<ServiceImpl<typeof FamilyService>>;
  return { state, auth, family };
}

const pressed = (name: string) =>
  screen.getByRole("button", { name }).getAttribute("aria-pressed");

const names = () =>
  screen.getAllByRole("listitem").map((item) => item.textContent);

describe("family page", () => {
  it("02AC64 lists the members with their role and marks the caller", async () => {
    const { auth, family } = server([lees]);
    renderAt("/family", auth, family);
    await screen.findByText("Gil");
    expect(names()).toEqual(["AnnAdminYou", "GilMember"]);
    screen.getByRole("heading", { name: "Members of The Lees" });
  });

  it("02AC68 has no control with a single family", async () => {
    const { auth, family } = server([lees]);
    renderAt("/family", auth, family);
    await screen.findByText("Gil");
    expect(screen.queryByRole("group", { name: "Your families" })).toBeNull();
    expect(screen.queryByRole("button", { name: "The Lees" })).toBeNull();
  });

  it("02AC68 shows the chosen family and nothing of the previous one", async () => {
    const { auth, family } = server();
    renderAt("/family", auth, family);
    await screen.findByText("Gil");
    expect([pressed("The Lees"), pressed("The Parks")]).toEqual([
      "true",
      "false",
    ]);
    fireEvent.click(screen.getByRole("button", { name: "The Parks" }));
    await screen.findByRole("heading", { name: "Members of The Parks" });
    await screen.findByText("Ann Park");
    expect(names()).toEqual(["Ann ParkAdminYou"]);
    expect(screen.queryByText("Gil")).toBeNull();
    expect([pressed("The Lees"), pressed("The Parks")]).toEqual([
      "false",
      "true",
    ]);
    expect(auth.switchFamily).toHaveBeenCalledTimes(1);

    // And back, asking again.
    fireEvent.click(screen.getByRole("button", { name: "The Lees" }));
    await screen.findByText("Gil");
    expect(screen.queryByText("Ann Park")).toBeNull();
    expect(family.listMembers).toHaveBeenCalledTimes(3);
  });

  it("02AC68 says that a switch failed", async () => {
    const { auth, family } = server();
    auth.switchFamily.mockImplementation(() => {
      throw new ConnectError("no", Code.Unavailable);
    });
    renderAt("/family", auth, family);
    await screen.findByText("Gil");
    fireEvent.click(screen.getByRole("button", { name: "The Parks" }));
    await screen.findByRole("alert");
    await screen.findByText("Gil");
  });

  it("02AC68 never shows another family's members when another tab switched", async () => {
    const { state, auth, family } = server();
    const answer = auth.getViewer;
    let release = () => {};
    const held = new Promise<void>((resolve) => {
      release = resolve;
    });
    let hold = false;
    const { queryClient } = renderAt(
      "/family",
      {
        ...auth,
        getViewer: async () => {
          if (hold) {
            await held;
          }
          return answer();
        },
      },
      family,
    );
    await screen.findByText("Gil");

    // The list answers before the caller does.
    state.active = "family-2";
    hold = true;
    void queryClient.invalidateQueries();
    await waitFor(() => expect(screen.queryByText("Gil")).toBeNull());
    expect(screen.queryByText("Ann Park")).toBeNull();
    screen.getByRole("heading", { name: "Members of The Lees" });

    release();
    await screen.findByRole("heading", { name: "Members of The Parks" });
    await screen.findByText("Ann Park");
  });

  it.each(["another tab", "this one"])(
    "02AC68 keeps another family's members out if the caller cannot be asked, switched by %s",
    async (by) => {
      const { state, auth, family } = server();
      const answer = auth.getViewer;
      let broken = false;
      auth.getViewer = () => {
        if (broken) {
          throw new ConnectError("no", Code.Unavailable);
        }
        return answer();
      };
      const { queryClient } = renderAt("/family", auth, family);
      await screen.findByText("Gil");

      broken = true;
      if (by === "another tab") {
        state.active = "family-2";
        void queryClient.invalidateQueries();
      } else {
        fireEvent.click(screen.getByRole("button", { name: "The Parks" }));
      }
      await screen.findByText("We could not update the page.");
      await waitFor(() => expect(family.listMembers).toHaveBeenCalledTimes(2));
      await waitFor(() => expect(screen.queryByText("Gil")).toBeNull());
      expect(screen.queryByText("Ann Park")).toBeNull();
    },
  );

  it("asks again after a list that failed", async () => {
    const { auth, family } = server();
    family.listMembers.mockImplementationOnce(() => {
      throw new ConnectError("no", Code.Unavailable);
    });
    renderAt("/family", auth, family);
    fireEvent.click(await screen.findByRole("button", { name: "Retry" }));
    await screen.findByText("Gil");
  });

  it("goes to the sign-in page once the session has ended", async () => {
    const { state, auth, family } = server();
    family.listMembers.mockImplementation(() => {
      state.signedIn = false;
      return signedOut();
    });
    const { history } = renderAt("/family", auth, family);
    await waitFor(() => expect(history.location.pathname).toBe("/sign-in"));
  });

  it("02AC64 is not linked without a session", async () => {
    renderAt("/");
    await screen.findByRole("link", { name: "Sign in" });
    expect(screen.queryByRole("link", { name: "Family" })).toBeNull();
  });

  it("02AC64 is linked from the header with a session", async () => {
    const { auth, family } = server();
    const { history } = renderAt("/", auth, family);
    fireEvent.click(await screen.findByRole("link", { name: "Family" }));
    await screen.findByText("Gil");
    expect(history.location.pathname).toBe("/family");
  });
});
