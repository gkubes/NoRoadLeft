import { expect, test } from "@playwright/test";

test("accepts a private walk invite and displays personal and shared progress", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  const token = "a".repeat(64);
  let accepted = false;
  await page.route("**/api/v1/**", async (route) => {
    const request = route.request();
    const path = new URL(request.url()).pathname;
    switch (path) {
      case "/api/v1/cities":
        return route.fulfill({ json: { items: [{ id: "seattle", slug: "seattle-wa" }] } });
      case "/api/v1/cities/seattle/neighborhoods":
        return route.fulfill({ json: {
          features: [{
            type: "Feature", id: "capitol-hill",
            geometry: { type: "MultiPolygon", coordinates: [[[[-122.33, 47.61], [-122.30, 47.61], [-122.30, 47.64], [-122.33, 47.61]]]] },
            properties: {
              name: "Capitol Hill", completionPercent: 25, exploredLengthM: 25, totalEligibleLengthM: 100,
              progressWithSharedWalks: { completionPercent: accepted ? 40 : 25, exploredLengthM: accepted ? 40 : 25, totalEligibleLengthM: 100 },
            },
          }],
        } });
      case "/api/v1/garmin":
        return route.fulfill({ json: { available: false, linked: false } });
      case "/api/v1/walk-sharing/invites/preview":
        expect(request.postDataJSON()).toEqual({ token });
        expect(request.headers()["x-noroadleft-request"]).toBe("browser");
        return route.fulfill({ json: { senderDisplayName: "Alex", mode: "single_walk", status: "open" } });
      case "/api/v1/walk-sharing/invites/accept":
        expect(request.postDataJSON()).toEqual({ token, displayName: "Jamie" });
        accepted = true;
        return route.fulfill({ json: { senderDisplayName: "Alex", mode: "single_walk", status: "accepted" } });
      default:
        return route.fulfill({ json: { items: [] } });
    }
  });

  await page.goto("/#walk-invite=" + token);
  await expect(page.getByText("Alex wants to share one walk with you.")).toBeVisible();
  await expect(page).toHaveURL(/\/$/);
  expect(accepted).toBe(false);
  await page.getByLabel("Your name for the sender").fill("Jamie");
  await page.getByRole("button", { name: "Accept invite" }).click();
  await expect(page.getByText("Walk accepted. It now contributes to your shared progress.")).toBeVisible();
  await page.getByRole("button", { name: "Progress", exact: true }).click();
  await expect(page.getByText("Walked by you")).toBeVisible();
  await expect(page.getByText("25.00%", { exact: true })).toBeVisible();
  await expect(page.getByText("40.00% with shared walks")).toBeVisible();
});
