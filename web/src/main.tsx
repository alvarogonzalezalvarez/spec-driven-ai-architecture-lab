import { createConnectTransport } from "@connectrpc/connect-web";
import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { App } from "./App";
import "./styles.css";

const container = document.getElementById("root");
if (container === null) {
  throw new Error("missing #root element in index.html");
}

// Same origin as the page: the Go server in production, the Vite proxy in dev.
// JSON (the default) keeps requests readable in the browser's devtools.
const transport = createConnectTransport({ baseUrl: "/" });

createRoot(container).render(
  <StrictMode>
    <App transport={transport} />
  </StrictMode>,
);
