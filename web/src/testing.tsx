import { create } from "@bufbuild/protobuf";
import {
  Code,
  ConnectError,
  createRouterTransport,
  type ServiceImpl,
} from "@connectrpc/connect";
import { QueryClient } from "@tanstack/react-query";
import { createMemoryHistory } from "@tanstack/react-router";
import { render } from "@testing-library/react";
import { vi } from "vitest";
import { App } from "./App";
import {
  AuthService,
  GetViewerResponseSchema,
  Role,
} from "./gen/giftlist/auth/v1/auth_pb";
import {
  HealthService,
  ServingStatus,
} from "./gen/giftlist/health/v1/health_pb";

// Test helpers: the real App against an in-memory server.

export function signedOut(): never {
  throw new ConnectError("sign in", Code.Unauthenticated);
}

export function viewer() {
  return create(GetViewerResponseSchema, {
    activeFamilyId: "family-1",
    memberships: [
      {
        familyId: "family-1",
        familyName: "The Lees",
        memberId: "member-1",
        role: Role.MEMBER,
        displayName: "Ann",
      },
    ],
  });
}

export function renderAt(
  path: string,
  auth: Partial<ServiceImpl<typeof AuthService>> = {},
) {
  const transport = createRouterTransport(({ service }) => {
    service(HealthService, {
      check: () => ({
        status: ServingStatus.SERVING,
        database: ServingStatus.SERVING,
      }),
    });
    service(AuthService, { getViewer: signedOut, ...auth });
  });
  const history = createMemoryHistory({ initialEntries: [path] });
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  const leave = vi.fn();
  const assign = vi.fn();
  render(
    <App
      transport={transport}
      history={history}
      queryClient={queryClient}
      browser={{ leave, assign }}
    />,
  );
  return { history, queryClient, leave, assign };
}
