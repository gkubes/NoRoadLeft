import type { Feature, FeatureCollection, LineString, MultiPolygon } from "geojson";

export type Neighborhood = Feature<MultiPolygon, {
  name: string;
  completionPercent: number;
  exploredLengthM: number;
  totalEligibleLengthM: number;
  progressWithSharedWalks?: { completionPercent: number; exploredLengthM: number; totalEligibleLengthM: number };
}> & { id: string };

export type RoadStatus = "completed" | "partial" | "unvisited";
export type Road = Feature<LineString, { name: string; status: RoadStatus; hasSidewalk: boolean }>;

type Neighborhoods = FeatureCollection<Neighborhood["geometry"], Neighborhood["properties"]> & {
  features: Neighborhood[];
};
type RoadPage = FeatureCollection<Road["geometry"], Road["properties"]> & { nextCursor?: string };

async function request<T>(path: string, options: RequestInit): Promise<T> {
  const headers = new Headers(options.headers);
  if (options.method && options.method !== "GET") headers.set("X-NoRoadLeft-Request", "browser");
  const response = await fetch("/api/v1" + path, {
    ...options,
    headers,
    credentials: "same-origin",
    cache: "no-store",
  });
  if (response.status === 401) {
    throw new SessionRequiredError("Sign in to continue.");
  }
  if (!response.ok) {
    const error = await response.json().catch(() => null);
    throw new Error(error?.detail || `Request failed (${response.status}).`);
  }
  return response.status === 204 ? undefined as T : response.json();
}

export class SessionRequiredError extends Error {}

export function createBrowserSession(token: string, signal: AbortSignal) {
  return request<void>("/session", { method: "POST", headers: { Authorization: "Bearer " + token }, signal });
}

export function endBrowserSession() {
  return request<void>("/session", { method: "DELETE" });
}

export const errorMessage = (error: unknown) =>
  error instanceof Error ? error.message : "Something went wrong. Try again.";

export async function seattleId(signal: AbortSignal) {
  const cities = await request<{ items: { id: string; slug: string }[] }>("/cities", { signal });
  const city = cities.items.find(({ slug }) => slug === "seattle-wa");
  if (!city) throw new Error("Seattle is unavailable on this API.");
  return city.id;
}

export async function neighborhoodsIn(cityId: string, signal: AbortSignal) {
  const collection = await request<Neighborhoods>(`/cities/${cityId}/neighborhoods`, { signal });
  return collection.features;
}

export function roadPage(id: string, cursor: string | undefined, signal: AbortSignal) {
  const query = cursor ? `?cursor=${encodeURIComponent(cursor)}` : "";
  return request<RoadPage>(`/neighborhoods/${id}/roads${query}`, { signal });
}

export type ActivitySummary = {
  id: string;
  source: "garmin" | "gpx";
  createdAt: string;
  newlyExploredLengthM: number;
  affectedNeighborhoodIds: string[];
};

export function activityPage(cursor: string | undefined, signal: AbortSignal) {
  const query = cursor ? `?cursor=${encodeURIComponent(cursor)}` : "";
  return request<{ items: ActivitySummary[]; nextCursor?: string }>(`/activities${query}`, { signal });
}

export async function importWalk(file: File, signal: AbortSignal, keepPrivate = false) {
  const body = new FormData();
  if (keepPrivate) body.append("keepPrivate", "true");
  body.append("file", new Blob([file], { type: "application/gpx+xml" }), file.name);
  const imported = await request<{ id: string; duplicate: boolean }>(
    "/activity-imports", { method: "POST", body, signal },
  );
  for (let attempt = 0; attempt < 40; attempt++) {
    signal.throwIfAborted();
    const result = await request<{ status: "queued" | "processing" | "completed" | "failed" }>(
      `/activity-imports/${imported.id}`, { signal },
    );
    if (result.status === "failed") throw new Error("The API could not save this walk. Try importing again.");
    if (result.status === "completed") return { id: imported.id, completed: true, duplicate: imported.duplicate };
    await new Promise((resolve) => setTimeout(resolve, 750));
  }
  return { id: imported.id, completed: false, duplicate: imported.duplicate };
}

export async function deleteAccount(signal: AbortSignal) {
  const response = await fetch("/api/v1/account", {
    method: "DELETE", headers: { "X-NoRoadLeft-Request": "browser" }, credentials: "same-origin", cache: "no-store", signal,
  });
  if (!response.ok) {
    const error = await response.json().catch(() => null);
    throw new Error(error?.detail || `Account deletion failed (${response.status}).`);
  }
}

export function garminStatus(signal: AbortSignal) {
  return request<{ available: boolean; linked: boolean }>("/garmin", { signal });
}

export function startGarminLink(signal: AbortSignal) {
  return request<{ url: string }>("/garmin", { method: "POST", signal });
}

export function disconnectGarmin(signal: AbortSignal) {
  return request<{ available: boolean; linked: boolean }>("/garmin", { method: "DELETE", signal });
}

export function walkSharingRequest<T = void>(path: string, method = "GET", body?: object, signal?: AbortSignal) {
  return request<T>("/walk-sharing" + path, {
    method, signal,
    ...(body && { headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) }),
  });
}
