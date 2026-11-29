import { expect, test } from "@playwright/test";

const neighborhood = {
  type: "Feature",
  id: "capitol-hill",
  geometry: {
    type: "MultiPolygon",
    coordinates: [[[[-122.33, 47.61], [-122.30, 47.61], [-122.30, 47.64], [-122.33, 47.64], [-122.33, 47.61]]]],
  },
  properties: { name: "Capitol Hill", completionPercent: 25, exploredLengthM: 402, totalEligibleLengthM: 1609 },
};

const secondNeighborhood = {
  ...neighborhood,
  id: "central-area",
  geometry: {
    type: "MultiPolygon",
    coordinates: [[[[-122.32, 47.59], [-122.29, 47.59], [-122.29, 47.61], [-122.32, 47.61], [-122.32, 47.59]]]],
  },
  properties: { ...neighborhood.properties, name: "Central Area", completionPercent: 19 },
};

test("shows the branded route animation while checking the browser session", async ({ page }) => {
  await page.route("**/api/v1/cities", async (route) => {
    await new Promise((resolve) => setTimeout(resolve, 150));
    await route.fulfill({ status: 401 });
  });

  await page.goto("/");
  const loading = page.getByRole("main", { name: "No Road Left is checking your session" });
  await expect(loading).toBeVisible();
  await expect(loading.getByRole("status")).toHaveText(/Checking your session/);
  await expect(loading.locator(".session-loading-route-draw")).toBeVisible();
  await expect(loading).toBeHidden();
  await expect(page.getByRole("heading", { name: /Walk every street/i })).toBeVisible();
});

test("sign in, locate, import a walk, refresh progress, and sign out", async ({ page, context }) => {
  await context.grantPermissions(["geolocation"]);
  await context.setGeolocation({ latitude: 47.62, longitude: -122.32 });

  await page.route("https://accounts.google.com/gsi/client", (route) => route.fulfill({
    contentType: "application/javascript",
    body: `
      window.google = {accounts: {id: {
        initialize({callback}) { this.signIn = callback; },
        renderButton(container) {
          const button = document.createElement("button");
          button.textContent = "Sign in with Google";
          button.onclick = () => this.signIn({credential: "test-token"});
          container.append(button);
        }
      }}};
    `,
  }));

  let garminLinked = false;
  await page.route("https://connect.garmin.com/oauth2Confirm?state=test", (route) => {
    garminLinked = true;
    return route.fulfill({ status: 303, headers: { location: "http://127.0.0.1:15173/?garmin=linked" } });
  });
  let imported = false;
  let roadPages = 0;
  let accountDeletes = 0;
  await page.route("**/api/v1/**", async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    const headers = await request.allHeaders();
    if (url.pathname === "/api/v1/session") {
      expect(headers["x-noroadleft-request"]).toBe("browser");
      if (request.method() === "POST") {
        expect(headers.authorization).toBe("Bearer test-token");
        return route.fulfill({ status: 204, headers: {
          "set-cookie": "__Host-nrl_session=browser-session; Secure; HttpOnly; SameSite=Lax; Path=/",
        } });
      }
      expect(request.method()).toBe("DELETE");
      expect(headers.authorization).toBeUndefined();
      return route.fulfill({ status: 204, headers: {
        "set-cookie": "__Host-nrl_session=; Max-Age=0; Secure; HttpOnly; SameSite=Lax; Path=/",
      } });
    }
    expect(headers.authorization).toBeUndefined();
    if (!headers.cookie?.includes("__Host-nrl_session=browser-session")) return route.fulfill({ status: 401 });
    if (request.method() !== "GET") expect(headers["x-noroadleft-request"]).toBe("browser");
    switch (url.pathname) {
      case "/api/v1/walk-sharing/connections":
      case "/api/v1/walk-sharing/invites":
      case "/api/v1/walk-sharing/shares":
        return route.fulfill({ json: { items: [] } });
      case "/api/v1/garmin":
        if (request.method() === "POST") {
          return route.fulfill({ json: { url: "https://connect.garmin.com/oauth2Confirm?state=test" } });
        }
        if (request.method() === "DELETE") garminLinked = false;
        return route.fulfill({ json: { available: true, linked: garminLinked } });
      case "/api/v1/cities":
        return route.fulfill({ json: { items: [{ slug: "seattle-wa", id: "seattle" }] } });
      case "/api/v1/cities/seattle/neighborhoods":
        return route.fulfill({ json: {
          type: "FeatureCollection",
          features: [{
            ...neighborhood,
            properties: {
              ...neighborhood.properties,
              completionPercent: imported ? 50 : 25,
            },
          }, secondNeighborhood],
        } });
      case "/api/v1/neighborhoods/central-area/roads":
        return route.fulfill({ json: { type: "FeatureCollection", features: [] } });
      case "/api/v1/neighborhoods/capitol-hill/roads":
        roadPages++;
        return route.fulfill({ json: {
          type: "FeatureCollection",
          features: [{
            type: "Feature",
            geometry: {
              type: "LineString",
              coordinates: [[-122.325, 47.62], [-122.315, 47.63]],
            },
            properties: { name: "Test Street", status: "completed", hasSidewalk: false },
          }],
          nextCursor: url.searchParams.has("cursor") ? undefined : "second-page",
        } });
      case "/api/v1/activities": {
        const cursor = url.searchParams.get("cursor");
        const summary = { newlyExploredLengthM: 402, affectedNeighborhoodIds: ["capitol-hill"] };
        if (cursor) {
          expect(cursor).toBe("garmin-walk");
          return route.fulfill({ json: { items: [
            { ...summary, id: "older-walk", source: "gpx", createdAt: "2025-01-01T12:00:00Z" },
          ] } });
        }
        return route.fulfill({ json: { items: [
          ...(imported ? [{ ...summary, id: "walk", source: "gpx", createdAt: "2026-01-01T12:00:00Z" }] : []),
          { ...summary, id: "garmin-walk", source: "garmin", createdAt: "2025-12-01T12:00:00Z" },
        ], nextCursor: "garmin-walk" } });
      }
      case "/api/v1/activity-imports":
        expect(request.method()).toBe("POST");
        expect(request.postData()).toContain('filename="walk.gpx"');
        return route.fulfill({ status: 202, json: { id: "walk", duplicate: false } });
      case "/api/v1/activity-imports/walk":
        imported = true;
        return route.fulfill({ json: { status: "completed" } });
      case "/api/v1/account":
        expect(request.method()).toBe("DELETE");
        accountDeletes++;
        return route.fulfill({ status: 202, json: { status: "accepted" }, headers: {
          "set-cookie": "__Host-nrl_session=; Max-Age=0; Secure; HttpOnly; SameSite=Lax; Path=/",
        } });
      default:
        throw new Error(`Unexpected request to ${url.pathname}`);
    }
  });

  await page.goto("/");
  await page.getByRole("button", { name: "Sign in with Google" }).click();
  await expect(page.getByRole("region", { name: "Completion" })).toContainText("25%");
  await expect.poll(() => roadPages).toBe(2);
  await expect(page.locator(".leaflet-roads-pane canvas")).toBeVisible();

  const locationButton = page.getByRole("region", { name: "Seattle street map" })
    .getByRole("button", { name: "My location" });
  await locationButton.click();
  await expect(page.locator(".leaflet-location-pane canvas")).toBeVisible();

  await page.locator('input[type="file"]').setInputFiles({
    name: "walk.gpx", mimeType: "application/gpx+xml", buffer: Buffer.from("<gpx/>"),
  });
  await expect(page.getByText("Walk imported. Progress updated.")).toBeVisible();
  await expect(page.getByRole("region", { name: "Completion" })).toContainText("50%");
  await expect.poll(() => roadPages).toBe(4);

  await page.getByRole("button", { name: "Activities" }).click();
  await expect(page.getByRole("heading", { name: "Activities" })).toBeVisible();
  await expect(page.getByRole("heading", { name: "GPX walk" })).toBeVisible();
  await page.getByRole("button", { name: /Garmin activity/ }).click();
  await expect(page.getByRole("heading", { name: "Garmin activity" })).toBeVisible();
  await page.getByRole("button", { name: "Load more activities" }).click();
  await expect(page.getByText("3 loaded")).toBeVisible();
  await expect(page.getByRole("heading", { name: "Garmin activity" })).toBeVisible();
  await expect(page.getByRole("button", { name: "Load more activities" })).toHaveCount(0);

  await page.getByRole("button", { name: "Progress" }).click();
  await expect(page.getByRole("heading", { name: "Progress" })).toBeVisible();
  await expect(page.getByText("Neighborhood coverage")).toBeVisible();

  await page.getByRole("button", { name: "Plan" }).click();
  await expect(page.getByRole("heading", { name: "Plan an outing" })).toBeVisible();
  await page.getByRole("button", { name: "Generate route" }).click();
  await expect(page.getByText(/Route generation is not connected/)).toBeVisible();

  await page.getByRole("button", { name: "Settings" }).click();
  await expect(page.getByRole("heading", { name: "Settings" })).toBeVisible();
  await expect(page.getByText("Garmin Connect")).toBeVisible();
  await expect(page.locator(".connection-list")).not.toContainText("Google");
  await expect(page.locator(".connection-list")).not.toContainText("GPX file import");

  const sidewalkFilter = page.getByRole("checkbox", { name: "Show only roads with mapped sidewalks" });
  await sidewalkFilter.check();
  const roadPagesBeforeFilter = roadPages;
  await page.getByRole("button", { name: "Map" }).click();
  await expect.poll(() => roadPages).toBe(roadPagesBeforeFilter + 2);
  await expect(page.locator(".leaflet-roads-pane canvas")).toHaveCount(0);
  await expect(page.getByRole("region", { name: "Completion" })).toContainText("50%");
  await page.getByRole("button", { name: "Settings" }).click();
  await expect(sidewalkFilter).toBeChecked();
  await sidewalkFilter.uncheck();

  await page.getByRole("button", { name: "Connect Garmin", exact: true }).click();
  await expect(page.getByText("Garmin is connected.", { exact: true })).toBeVisible();
  await expect(page.getByRole("heading", { name: "Settings" })).toBeVisible();
  await expect(page.getByRole("button", { name: "Sign in with Google" })).toHaveCount(0);
  await page.getByRole("button", { name: "Disconnect Garmin" }).click();
  await expect(page.getByRole("button", { name: "Connect Garmin", exact: true })).toBeVisible();

  await page.setViewportSize({ width: 390, height: 844 });
  const mobileNavigation = page.locator(".mobile-app-navigation");
  await expect(mobileNavigation).toBeVisible();
  for (const label of ["Map", "Activities", "Progress", "Plan", "Settings"]) {
    await expect(mobileNavigation.getByRole("button", { name: label }).locator("svg")).toBeVisible();
  }
  await mobileNavigation.getByRole("button", { name: "Map" }).click();
  await expect(mobileNavigation.getByRole("button", { name: "Live" })).toHaveAttribute("aria-current", "page");
  await expect(mobileNavigation.getByRole("button", { name: "Walks" })).toBeVisible();
  await expect(page.locator(".map-panel")).toHaveJSProperty("clientHeight", 844);
  const browse = page.getByRole("button", { name: "Browse Seattle neighborhoods" });
  await browse.click();
  await expect(page.getByText("Tap a percentage to explore")).toBeVisible();
  await page.getByRole("button", { name: "Capitol Hill: 50% complete" }).click();
  await expect(page.getByRole("region", { name: "Neighborhood details" })).toContainText("50%");
  await page.getByRole("button", { name: "Make this my neighborhood" }).click();
  await expect(page.getByRole("region", { name: "Completion" })).toContainText("50%");

  const zoomOut = page.getByRole("button", { name: "Zoom out" });
  for (let i = 0; i < 5; i++) await zoomOut.press("Enter");
  await expect(page.getByText("Zoom in for neighborhood detail")).toBeVisible();
  await expect(page.getByRole("button", { name: /Central Seattle: .* complete/ })).toBeVisible();
  await page.getByRole("button", { name: /Central Seattle: .* complete/ }).click();
  await expect(page.getByText("Zoom in for neighborhood detail")).toBeHidden();

  await page.getByRole("button", { name: "Map tools" }).click();
  await page.getByLabel("Seattle neighborhood").selectOption("central-area");
  await expect(page.getByRole("region", { name: "Neighborhood details" })).toContainText("Central Area");
  await page.getByRole("button", { name: "Make this my neighborhood" }).click();
  await page.setViewportSize({ width: 1280, height: 720 });
  await page.reload();
  await expect(browse).toContainText("Central Area");
  await expect(page.getByRole("region", { name: "Completion" })).toContainText("19%");
  await expect(page.getByRole("button", { name: "Sign in with Google" })).toHaveCount(0);
  await page.getByRole("button", { name: "Settings" }).click();
  await page.getByRole("button", { name: "Sign Out" }).click();
  await page.reload();
  await expect(page.getByRole("button", { name: "Sign in with Google" })).toBeVisible();
  await expect(page.getByRole("button", { name: "Sign in with Google" })).toBeVisible();
  await expect(page.getByRole("heading", { name: /Walk every street/i })).toBeVisible();

  await page.getByRole("button", { name: "Sign in with Google" }).click();
  await page.getByRole("button", { name: "Settings" }).click();
  page.once("dialog", (dialog) => dialog.accept());
  await page.getByRole("button", { name: "Delete account" }).click();
  await expect.poll(() => accountDeletes).toBe(1);
  await expect(page.getByText(/account deletion request was received/i)).toBeVisible();
});

test("public information pages are available before sign in", async ({ page }) => {
  await page.goto("/how-it-works");
  await expect(page.getByRole("heading", { name: /Your route becomes a map/i })).toBeVisible();
  await expect(page.getByRole("link", { name: "Read the privacy policy" })).toHaveAttribute("href", "/privacy");

  await page.goto("/privacy");
  await expect(page.getByRole("heading", { name: "Privacy Policy" })).toBeVisible();
  await expect(page.getByRole("link", { name: "privacy@noroadleft.com" })).toHaveAttribute("href", "mailto:privacy@noroadleft.com");
});
