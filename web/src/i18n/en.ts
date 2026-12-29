import type { Messages } from "./es";

export const en: Messages = {
  language: "Language",
  signOut: "Sign out",
  signOutFailed: "We could not sign you out. Try again.",
  greeting: (name: string) => `Hello, ${name}`,
  family: (name: string) => `Family: ${name}`,
  pageFailed: "Something went wrong. Reload the page.",
  notFound: "This page does not exist.",
  backHome: "Back to the start",
};
