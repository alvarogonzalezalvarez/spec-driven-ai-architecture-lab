import { expect, type Page, test } from "@playwright/test";

// The only part of Node used here, declared instead of depending on @types/node.
declare const process: { env: Record<string, string | undefined> };

// `mise run e2e` prints one invitation for each pathway and says where the mail
// and the mock provider listen.
function fromTask(name: string): string {
  const value = process.env[name];
  if (!value) {
    throw new Error(`${name} is not set: run these tests with mise run e2e`);
  }
  return value;
}

// The code of the latest mail to address, once it has arrived.
async function mailedCode(page: Page, address: string): Promise<string> {
  const mail = fromTask("E2E_MAIL_URL");
  let code: string | undefined;
  await expect
    .poll(async () => {
      const list = await page.request.get(`${mail}/api/v1/messages`);
      const { messages } = (await list.json()) as {
        messages: { ID: string; To: { Address: string }[] }[];
      };
      const latest = messages.find((message) =>
        message.To.some((to) => to.Address === address),
      );
      if (latest) {
        const one = await page.request.get(
          `${mail}/api/v1/message/${latest.ID}`,
        );
        const { Text } = (await one.json()) as { Text: string };
        code = /\b\d{8}\b/.exec(Text)?.[0];
      }
      return code;
    })
    .toBeDefined();
  return code ?? "";
}

// What both pathways share once the join form shows.
async function joinReloadAndSignOut(page: Page, family: string) {
  await page.getByRole("button", { name: "Join", exact: true }).click();
  const membership = page.getByText(`Family: ${family}`);
  await expect(membership).toBeVisible();

  await page.reload();
  await expect(membership).toBeVisible();

  await page.getByRole("button", { name: "Sign out" }).click();
  await expect(page.getByRole("link", { name: "Sign in" })).toBeVisible();
  await expect(membership).toBeHidden();
  await page.reload();
  await expect(page.getByRole("link", { name: "Sign in" })).toBeVisible();
}

test("02AC47 join with an emailed code, reload and sign out", async ({
  page,
}) => {
  const address = "e2e-email@example.com";
  await page.goto(fromTask("E2E_INVITE_EMAIL"));
  await expect(page).toHaveURL(/\/sign-in$/);

  await page.getByLabel("Email address").fill(address);
  await page.getByRole("button", { name: "Email me a code" }).click();
  await page.getByLabel("8-digit code").fill(await mailedCode(page, address));
  await page.getByRole("button", { name: "Check the code" }).click();

  await page.getByLabel("Your name in the family").fill("Email Person");
  await joinReloadAndSignOut(page, "e2e-email");
});

test("02AC47 join with Google, reload and sign out", async ({ page }) => {
  await page.goto(fromTask("E2E_INVITE_GOOGLE"));
  await page.getByRole("button", { name: "Continue with Google" }).click();

  // The login form of mock-oauth2-server.
  await page.locator('input[name="username"]').fill("e2e-google");
  await page.locator('textarea[name="claims"]').fill(
    JSON.stringify({
      email: "e2e-google@example.com",
      email_verified: true,
      name: "Google Person",
    }),
  );
  await page.locator('[type="submit"]').click();

  await expect(page.getByLabel("Your name in the family")).toHaveValue(
    "Google Person",
  );
  await joinReloadAndSignOut(page, "e2e-google");
});
