import { forgetSessionToken } from "./session";
import type { Feature, FeatureCollection, LineString, MultiPolygon } from "geojson";

export type Neighborhood = Feature<MultiPolygon, {
  name: string;
  completionPercent: number;
  exploredLengthM: number;
  totalEligibleLengthM: number;
}> & { id: string };

export type RoadStatus = "completed" | "partial" | "unvisited";
export type Road = Feature<LineString, { name: string; status: RoadStatus }>;

type Neighborhoods = FeatureCollection<Neighborhood["geometry"], Neighborhood["properties"]> & {
  features: Neighborhood[];
};
type RoadPage = FeatureCollection<Road["geometry"], Road["properties"]> & { nextCursor?: string };

async function request<T>(token: string, path: string, options: RequestInit): Promise<T> {
  const response = await fetch("/api/v1" + path, {
    ...options,
    headers: { Authorization: "Bearer " + token },
    cache: "no-store",
  });
  if (response.status === 401) {
    forgetSessionToken(token);
    throw new Error("Sign-in failed or expired. Sign out and sign in again.");
  }
  if (!response.ok) {
    const error = await response.json().catch(() => null);
    throw new Error(error?.detail || `Request failed (${response.status}).`);
  }
  return response.json();
}

export const errorMessage = (error: unknown) =>
  error instanceof Error ? error.message : "Something went wrong. Try again.";

export async function seattleId(token: string, signal: AbortSignal) {
  const cities = await request<{ items: { id: string; slug: string }[] }>(token, "/cities", { signal });
  const city = cities.items.find(({ slug }) => slug === "seattle-wa");
  if (!city) throw new Error("Seattle is unavailable on this API.");
  return city.id;
}

export async function neighborhoodsIn(token: string, cityId: string, signal: AbortSignal) {
  const collection = await request<Neighborhoods>(token, `/cities/${cityId}/neighborhoods`, { signal });
  return collection.features;
}

export function roadPage(token: string, id: string, cursor: string | undefined, signal: AbortSignal) {
  const query = cursor ? `?cursor=${encodeURIComponent(cursor)}` : "";
  return request<RoadPage>(token, `/neighborhoods/${id}/roads${query}`, { signal });
}

export async function importWalk(token: string, file: File, signal: AbortSignal) {
  const body = new FormData();
  body.append("file", new Blob([file], { type: "application/gpx+xml" }), file.name);
  const imported = await request<{ id: string; duplicate: boolean }>(
    token, "/activity-imports", { method: "POST", body, signal },
  );
  for (let attempt = 0; attempt < 40; attempt++) {
    signal.throwIfAborted();
    const result = await request<{ status: "queued" | "processing" | "completed" | "failed" }>(
      token, `/activity-imports/${imported.id}`, { signal },
    );
    if (result.status === "failed") throw new Error("The API could not save this walk. Try importing again.");
    if (result.status === "completed") return { id: imported.id, completed: true, duplicate: imported.duplicate };
    await new Promise((resolve) => setTimeout(resolve, 750));
  }
  return { id: imported.id, completed: false, duplicate: imported.duplicate };
}

export async function deleteAccount(token: string, signal: AbortSignal) {
  const response = await fetch("/api/v1/account", {
    method: "DELETE",
    headers: { Authorization: "Bearer " + token },
    cache: "no-store",
    signal,
  });
  if (response.status !== 202) {
    const error = await response.json().catch(() => null);
    throw new Error(error?.detail || `Account deletion failed (${response.status}).`);
  }
}

export function garminStatus(token: string, signal: AbortSignal) {
  return request<{ available: boolean; linked: boolean }>(token, "/garmin", { signal });
}

export function startGarminLink(token: string, signal: AbortSignal) {
  return request<{ url: string }>(token, "/garmin", { method: "POST", signal });
}

export function disconnectGarmin(token: string, signal: AbortSignal) {
  return request<{ available: boolean; linked: boolean }>(token, "/garmin", { method: "DELETE", signal });
}
