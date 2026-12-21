import { expect, test } from "@playwright/test";

test("AC-19: the page shows SERVING for the service and the database", async ({
  page,
}) => {
  await page.goto("/");
  await expect(page.getByRole("heading", { name: "Giftlist" })).toBeVisible();
  // exact: "SERVING" is a substring of "NOT_SERVING", so a substring match would
  // pass when the check reports the opposite.
  await expect(
    page.getByText("Service: SERVING", { exact: true }),
  ).toBeVisible();
  await expect(
    page.getByText("Database: SERVING", { exact: true }),
  ).toBeVisible();
});
