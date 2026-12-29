import { createContext } from "react";

// What the app asks of the browser beyond routing. Tests replace it.
export type Browser = {
  // Loads the start page again, so that nothing of the previous session stays
  // in memory.
  leave: () => void;
  // Goes to another site: Google's.
  assign: (url: string) => void;
};

export const BrowserContext = createContext<Browser>({
  leave: () => window.location.replace("/"),
  assign: (url) => window.location.assign(url),
});
