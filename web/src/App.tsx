import type { Transport } from "@connectrpc/connect";
import { TransportProvider, useQuery } from "@connectrpc/connect-query";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { useState } from 'react';
import {
  HealthService,
  ServingStatus,
} from "./gen/giftlist/health/v1/health_pb";

// An explicit switch instead of the generated enum's reverse mapping, so the
// text on the page does not depend on how the enum is emitted.
function label(status: ServingStatus): string {
  switch (status) {
    case ServingStatus.SERVING:
      return "SERVING";
    case ServingStatus.NOT_SERVING:
      return "NOT_SERVING";
    default:
      return "UNKNOWN";
  }
}

function HealthStatus() {
  const { data, isPending, isError } = useQuery(HealthService.method.check);
  if (isPending) {
    return <p>Checking…</p>;
  }
  if (isError) {
    // The error detail is not rendered: the page shows that the check failed,
    // not why.
    return <p>Health check failed</p>;
  }
  return (
    <>
      <p>Service: {label(data.status)}</p>
      <p>Database: {label(data.database)}</p>
    </>
  );
}

export function App({ transport }: { transport: Transport }) {
  // One client per mounted App, so nothing is cached across mounts. retry is
  // off on purpose: the health indicator must show a failure immediately, not
  // after the default retries with backoff.
  const [queryClient] = useState(
    () => new QueryClient({ defaultOptions: { queries: { retry: false } } }),
  );
  return (
    <TransportProvider transport={transport}>
      <QueryClientProvider client={queryClient}>
        <main>
          <h1>Giftlist</h1>
          <HealthStatus />
        </main>
      </QueryClientProvider>
    </TransportProvider>
  );
}
