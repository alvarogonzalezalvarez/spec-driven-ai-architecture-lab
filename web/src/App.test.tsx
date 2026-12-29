import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { App } from "./App";
import {
  HealthService,
  ServingStatus,
} from "./gen/giftlist/health/v1/health_pb";

// Vitest runs without globals here, so Testing Library does not register its
// automatic cleanup: unmount after every test to keep the DOM empty.
afterEach(cleanup);

type Health = { status: ServingStatus; database: ServingStatus };
type Check = () => Health | Promise<Health>;

// Renders the real App against an in-memory server that serves the generated
// HealthService with the given handler.
function renderApp(check: Check) {
  const handler = vi.fn(check);
  const transport = createRouterTransport(({ service }) => {
    service(HealthService, { check: handler });
  });
  render(<App transport={transport} />);
  return handler;
}

describe("health status page", () => {
  it.each([
    {
      name: "service and database serving",
      status: ServingStatus.SERVING,
      database: ServingStatus.SERVING,
      service: "SERVING",
      db: "SERVING",
    },
    {
      name: "service and database not serving",
      status: ServingStatus.NOT_SERVING,
      database: ServingStatus.NOT_SERVING,
      service: "NOT_SERVING",
      db: "NOT_SERVING",
    },
    {
      name: "service serving, database not serving",
      status: ServingStatus.SERVING,
      database: ServingStatus.NOT_SERVING,
      service: "SERVING",
      db: "NOT_SERVING",
    },
    {
      name: "service status unspecified",
      status: ServingStatus.UNSPECIFIED,
      database: ServingStatus.SERVING,
      service: "UNKNOWN",
      db: "SERVING",
    },
    {
      name: "database status unspecified",
      status: ServingStatus.SERVING,
      database: ServingStatus.UNSPECIFIED,
      service: "SERVING",
      db: "UNKNOWN",
    },
  ])(
    "AC-16 shows the health status: $name",
    async ({ status, database, service, db }) => {
      // The answer is held back until the page has shown that it waits for it.
      let answer = () => {};
      const answered = new Promise<Health>((resolve) => {
        answer = () => resolve({ status, database });
      });
      const check = renderApp(() => answered);

      expect(await screen.findByText("Checking…")).toBeDefined();
      answer();

      // findByText waits for the query to settle; there are no timers here.
      await screen.findByText(`Service: ${service}`);
      expect(screen.getByText(`Database: ${db}`)).toBeDefined();
      expect(screen.queryByText("Checking…")).toBeNull();
      // The values come from the generated client calling the handler.
      expect(check).toHaveBeenCalledTimes(1);
    },
  );

  it("AC-16 shows a failure without the error detail", async () => {
    const check = renderApp(() => {
      throw new ConnectError("boom", Code.Unavailable);
    });

    await screen.findByText("Health check failed");
    expect(screen.queryByText(/boom/)).toBeNull();
    // retry is off: the failure is shown after a single call.
    expect(check).toHaveBeenCalledTimes(1);
  });
});
