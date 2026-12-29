import { createContext } from "react";

// Loads the start page again, so that nothing of the previous session stays in
// memory. Tests replace it.
export const LeaveContext = createContext<() => void>(() =>
  window.location.replace("/"),
);
