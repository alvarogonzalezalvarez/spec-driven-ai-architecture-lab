import {
  createRootRoute,
  createRoute,
  createRouter,
  type RouterHistory,
} from "@tanstack/react-router";
import { Layout } from "./Layout";
import { Account } from "./pages/Account";
import { Family } from "./pages/Family";
import { Home } from "./pages/Home";
import { Invite } from "./pages/Invite";
import { Join } from "./pages/Join";
import { NotFound } from "./pages/NotFound";
import { PageError } from "./pages/PageError";
import { SignIn } from "./pages/SignIn";

// Routes are written by hand: no file-based routing, so no code generation.
const rootRoute = createRootRoute({
  component: Layout,
  notFoundComponent: NotFound,
});

// The outcome that the sign-in page shows.
const outcomeSearch = (
  search: Record<string, unknown>,
): { outcome?: string } =>
  typeof search.outcome === "string" ? { outcome: search.outcome } : {};

const homeRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/",
  component: Home,
});

const signInRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/sign-in",
  component: SignIn,
  validateSearch: outcomeSearch,
});

const accountRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/account",
  component: Account,
  validateSearch: outcomeSearch,
});

const familyRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/family",
  component: Family,
});

const joinRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/join",
  component: Join,
});

// Whatever follows /invite/, like the server's route: the SPA never reads the
// token.
const inviteRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/invite/$",
  component: Invite,
  validateSearch: outcomeSearch,
});

const routeTree = rootRoute.addChildren([
  homeRoute,
  signInRoute,
  joinRoute,
  inviteRoute,
  accountRoute,
  familyRoute,
]);

export function createAppRouter(history?: RouterHistory) {
  return createRouter({
    routeTree,
    history,
    defaultErrorComponent: PageError,
  });
}

declare module "@tanstack/react-router" {
  interface Register {
    router: ReturnType<typeof createAppRouter>;
  }
}
