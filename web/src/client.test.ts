import { create } from "@bufbuild/protobuf";
import { createClient, createRouterTransport } from "@connectrpc/connect";
import { describe, expect, it } from "vitest";
import {
  CheckRequestSchema,
  CheckResponseSchema,
  HealthService,
  ServingStatus,
} from "./gen/giftlist/health/v1/health_pb";

describe("generated client", () => {
  it("AC-14 generated client exposes HealthService.Check", () => {
    expect(HealthService.typeName).toBe("giftlist.health.v1.HealthService");
    expect(HealthService.method.check.name).toBe("Check");
    expect(HealthService.method.check.methodKind).toBe("unary");
  });

  it("AC-14 the service descriptor is wired to the generated messages", () => {
    expect(HealthService.method.check.input).toBe(CheckRequestSchema);
    expect(HealthService.method.check.output).toBe(CheckResponseSchema);
  });

  it("AC-14 createClient accepts the generated service descriptor", async () => {
    const transport = createRouterTransport(({ service }) => {
      service(HealthService, {
        check: () => ({
          status: ServingStatus.SERVING,
          database: ServingStatus.NOT_SERVING,
        }),
      });
    });
    const client = createClient(HealthService, transport);

    const res = await client.check({});

    expect(res.status).toBe(ServingStatus.SERVING);
    expect(res.database).toBe(ServingStatus.NOT_SERVING);
  });

  it("AC-14 generated messages keep the values they are created with", () => {
    const res = create(CheckResponseSchema, {
      status: ServingStatus.SERVING,
      database: ServingStatus.NOT_SERVING,
    });
    expect(res.status).toBe(ServingStatus.SERVING);
    expect(res.database).toBe(ServingStatus.NOT_SERVING);
  });
});
