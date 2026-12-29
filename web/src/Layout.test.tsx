import { Code, ConnectError } from "@connectrpc/connect";
import { cleanup, fireEvent, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { renderAt, signedOut, viewer } from "./testing";

afterEach(cleanup);

// jsdom prefers en-US.
const signOutButton = { name: "Sign out" };

describe("02AC45 sign out", () => {
  it.each(["/", "/no-such-page"])(
    "02AC45 %s shows it with a session, and using it empties the cache",
    async (path) => {
      const signOut = vi.fn(() => ({}));
      const { queryClient, leave } = renderAt(path, {
        getViewer: viewer,
        signOut,
      });

      fireEvent.click(await screen.findByRole("button", signOutButton));

      await waitFor(() => expect(leave).toHaveBeenCalledTimes(1));
      expect(signOut).toHaveBeenCalledTimes(1);
      expect(queryClient.getQueryCache().getAll()).toHaveLength(0);
    },
  );

  it("02AC45 is not shown without a session", async () => {
    const { queryClient } = renderAt("/");

    await screen.findByText("Service: SERVING");
    // Both queries have settled, the refused viewer included.
    await waitFor(() => expect(queryClient.isFetching()).toBe(0));
    expect(queryClient.getQueryCache().getAll()).toHaveLength(3);
    expect(screen.queryByRole("button", signOutButton)).toBeNull();
  });

  it("02AC45 says so when it fails, and keeps the session", async () => {
    const { leave } = renderAt("/", {
      getViewer: viewer,
      signOut: () => {
        throw new ConnectError("down", Code.Unavailable);
      },
    });

    fireEvent.click(await screen.findByRole("button", signOutButton));

    await screen.findByRole("alert");
    expect(leave).not.toHaveBeenCalled();
  });

  it("02AC45 leaves when the session had already ended", async () => {
    const { leave } = renderAt("/", {
      getViewer: viewer,
      signOut: () => {
        throw new ConnectError("gone", Code.Unauthenticated);
      },
    });

    fireEvent.click(await screen.findByRole("button", signOutButton));

    await waitFor(() => expect(leave).toHaveBeenCalledTimes(1));
    expect(screen.queryByRole("alert")).toBeNull();
  });

  it("02AC45 goes away once the session is refused, cached data or not", async () => {
    let ended = false;
    const { queryClient } = renderAt("/", {
      getViewer: () => (ended ? signedOut() : viewer()),
    });
    await screen.findByRole("button", signOutButton);

    ended = true;
    await queryClient.refetchQueries();

    await waitFor(() =>
      expect(screen.queryByRole("button", signOutButton)).toBeNull(),
    );
    expect(screen.queryByText("Family: The Lees")).toBeNull();
  });

  it("02AC45 stays away when a later check fails, and returns on sign-in", async () => {
    let answer: () => ReturnType<typeof viewer> = viewer;
    const { queryClient } = renderAt("/", { getViewer: () => answer() });
    await screen.findByRole("button", signOutButton);
    answer = signedOut;
    await queryClient.refetchQueries();
    await screen.findByRole("link", { name: "Sign in" });

    answer = () => {
      throw new ConnectError("down", Code.Unavailable);
    };
    await queryClient.refetchQueries();

    expect(screen.queryByRole("button", signOutButton)).toBeNull();
    expect(screen.queryByText("Family: The Lees")).toBeNull();
    expect(screen.getByRole("link", { name: "Sign in" })).toBeDefined();

    answer = viewer;
    await queryClient.refetchQueries();
    await screen.findByText("Family: The Lees");
  });

  it("02AC46 an unknown session offers a retry on the start page", async () => {
    let down = true;
    renderAt("/", {
      getViewer: () => {
        if (down) {
          throw new ConnectError("down", Code.Unavailable);
        }
        return viewer();
      },
    });
    const retry = await screen.findByRole("button", { name: "Retry" });
    expect(screen.queryByRole("link", { name: "Sign in" })).toBeNull();

    down = false;
    fireEvent.click(retry);

    await screen.findByText("Family: The Lees");
  });
});
