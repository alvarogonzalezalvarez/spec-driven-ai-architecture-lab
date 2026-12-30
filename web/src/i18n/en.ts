import type { Messages } from "./es";

export const en: Messages = {
  language: "Language",
  signOut: "Sign out",
  signOutFailed: "We could not sign you out. Try again.",
  greeting: (name: string) => `Hello, ${name}`,
  family: (name: string) => `Family: ${name}`,
  pageFailed: "Something went wrong. Reload the page.",
  signIn: "Sign in",
  signInTitle: "Sign in to Giftlist",
  google: "Continue with Google",
  email: "Email address",
  sendCode: "Email me a code",
  codeSent: (address: string) =>
    `If ${address} can receive a code, we have sent one. It expires in 10 minutes.`,
  code: "8-digit code",
  verify: "Check the code",
  resend: "Send another code",
  otherEmail: "Use another email",
  otherAccount: "Use another account",
  invalidAddress: "That email address is not valid.",
  invalidCode: "The code is not valid or has expired.",
  requestFailed: "That did not work. Try again.",
  retry: "Retry",
  loading: "Loading…",
  outcomeFailed: "We could not sign you in.",
  outcomeAskOperator:
    "This address already belongs to another Google account. Ask whoever runs the app for help.",
  outcomeAskOperatorOrCode:
    "This address already belongs to another Google account. You can sign in with an emailed code or ask whoever runs the app for help.",
  outcomeUseGoogle: "This address signs in with Google.",
  outcomeNeedsInvitation:
    "You need an invitation. Ask whoever runs your family for one.",
  outcomeEmailUnverified:
    "Google has not verified that address. Sign in with an emailed code.",
  confirmLink:
    "You already have an account with the address of your Google account. Confirm with an emailed code to join them.",
  joinTitle: (family: string) => `Join the ${family} family`,
  displayName: "Your name in the family",
  accept: "Join",
  reject: "Do not join",
  invalidName: "The name must have 1 to 80 characters.",
  alreadyMember: "You are already in this family.",
  continue: "Continue",
  pendingInvitation: "You have an invitation waiting",
  invited: "You have an invitation. Sign in to join the family.",
  invalidInvitation:
    "We could not open the invitation: it may no longer work, or something failed for a moment. Open the link again shortly. If you are already in the family, sign in here.",
  webview:
    "You are in another app's browser, where signing in with Google is not possible.",
  openInBrowser: "Open in browser",
  openInBrowserHelp:
    "Open the menu of this app and choose to open in the browser, or copy the link and paste it there.",
  browserLink: "Link for the browser",
  copyLink: "Copy link",
  copied: "Link copied.",
  notFound: "This page does not exist.",
  backHome: "Back to the start",
  account: "Account",
  accountTitle: "Your account",
  verifyIntro: (address: string) =>
    `To see and change your account, confirm that it is you with a code sent to ${address}.`,
  noAddress:
    "Your account has no verified email address. Ask whoever runs the app for help.",
  sessions: "Open sessions",
  thisSession: "This session",
  unknownDevice: "Unknown device",
  signedInAt: (date: string) => `Signed in: ${date}`,
  lastUsedAt: (date: string) => `Last used: ${date}`,
  endSession: "End",
  endOtherSessions: "End the other sessions",
  signOutEverywhere: "Sign out everywhere",
};
