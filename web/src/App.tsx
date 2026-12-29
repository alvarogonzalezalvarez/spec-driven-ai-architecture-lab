import type { Transport } from "@connectrpc/connect";
import { TransportProvider } from "@connectrpc/connect-query";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { type RouterHistory, RouterProvider } from "@tanstack/react-router";
import { useState } from "react";
import { type Browser, BrowserContext } from "./browser";
import { I18nProvider } from "./i18n";
import { createAppRouter } from "./router";

type Props = {
  transport: Transport;
  // The browser's own when absent.
  history?: RouterHistory;
  queryClient?: QueryClient;
  browser?: Browser;
};

// retry is off on purpose: the health indicator must show a failure immediately,
// and a refused session must not be asked again with backoff.
function newQueryClient() {
  return new QueryClient({ defaultOptions: { queries: { retry: false } } });
}

export function App({ transport, history, queryClient, browser }: Props) {
  // One client and router per mounted App, so nothing is cached across mounts.
  const [client] = useState(() => queryClient ?? newQueryClient());
  const [router] = useState(() => createAppRouter(history));
  const content = (
    <TransportProvider transport={transport}>
      <QueryClientProvider client={client}>
        <I18nProvider>
          <RouterProvider router={router} />
        </I18nProvider>
      </QueryClientProvider>
    </TransportProvider>
  );
  return browser ? (
    <BrowserContext value={browser}>{content}</BrowserContext>
  ) : (
    content
  );
}
