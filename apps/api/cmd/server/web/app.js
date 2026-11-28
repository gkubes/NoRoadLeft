"use strict";

const element = (id) => document.getElementById(id);
const areaPicker = element("area");
const notice = element("notice");
const accessNotice = element("access-notice");
const tokenInput = element("token");
const connect = element("connect");
const upload = element("upload");
const gpx = element("gpx");

let token = "";
let cityId = "";
let neighborhoods = [];
let currentId = "";
let session = 0;
let roadRequest;
const map = L.map("map", { zoomControl: false, minZoom: 9, maxZoom: 19 })
  .setView([47.6167, -122.321], 12);
L.control.zoom({ position: "topright" }).addTo(map);
map.attributionControl.setPrefix(false);
map.attributionControl.addAttribution('<a href="https://www.openstreetmap.org/copyright">© OpenStreetMap contributors</a> · City of Seattle CRA');

const boundaries = L.geoJSON(null, {
  style: (feature) => feature.id === currentId
    ? { color: "#567e62", weight: 2, fillColor: "#f5f3e4", fillOpacity: .92, dashArray: "6 4" }
    : { color: "#97b2a8", weight: 1, fillColor: "#e5ece6", fillOpacity: .85 },
  onEachFeature: (feature, layer) => layer.on("click", () => choose(feature.id)),
}).addTo(map);
const colors = { completed: "#34764e", partial: "#b76a25", unvisited: "#798b8d" };
const roads = L.geoJSON(null, {
  renderer: L.canvas({ tolerance: 5 }),
  style: ({ properties }) => ({
    color: colors[properties.status], weight: properties.status === "unvisited" ? 1.7 : 3.7,
    opacity: 0.9,
  }),
  onEachFeature: ({ properties }, layer) => {
    const label = document.createElement("span");
    label.textContent = properties.name || "Unnamed road";
    layer.bindTooltip(label, { sticky: true });
  },
}).addTo(map);
let marker;
new ResizeObserver(() => map.invalidateSize({ pan: false })).observe(element("map"));

async function api(path, options = {}) {
  const response = await fetch("/api/v1" + path, {
    ...options,
    headers: { Authorization: "Bearer " + token },
    cache: "no-store",
  });
  if (!response.ok) {
    const detail = await response.json().catch(() => ({}));
    if (response.status === 401) throw new Error("Sign-in failed or expired. Check your credentials and reconnect.");
    throw new Error(detail.detail || `Request failed (${response.status}).`);
  }
  return response.json();
}

function percent(value) {
  if (value > 0 && value < 0.01) return "<0.01%";
  if (value < 100 && value >= 99.995) return ">99.99%";
  return `${Number(value.toFixed(2))}%`;
}

const miles = (meters) => (meters / 1609.344).toFixed(2);

function syncProgress(area) {
  const progress = area?.properties;
  element("area-name").textContent = progress?.name || "Neighborhood progress";
  element("percent").textContent = progress ? percent(progress.completionPercent) : "—";
  element("percent-label").hidden = !progress;
  element("bar").value = progress?.completionPercent ?? 0;
  element("distance").textContent = progress
    ? `${miles(progress.exploredLengthM)} of ${miles(progress.totalEligibleLengthM)} mi explored`
    : "Connect to see your walking progress.";
}

async function refreshAreas() {
  const activeSession = session;
  const collection = await api(`/cities/${cityId}/neighborhoods`);
  if (activeSession !== session) return false;
  neighborhoods = collection.features;
  const options = [...neighborhoods].sort((a, b) => a.properties.name.localeCompare(b.properties.name))
    .map(({ id, properties }) => new Option(properties.name, id));
  areaPicker.replaceChildren(...options);
  boundaries.clearLayers().addData(collection);
  return true;
}

async function choose(id, { fit = true } = {}) {
  const area = neighborhoods.find((feature) => feature.id === id);
  if (!area) return;
  currentId = id;
  areaPicker.value = id;
  syncProgress(area);
  boundaries.setStyle(boundaries.options.style);
  if (fit) {
    const bounds = boundaries.getLayers().find((layer) => layer.feature.id === id)?.getBounds();
    if (bounds?.isValid()) map.fitBounds(bounds, { padding: [35, 55], maxZoom: 16 });
  }
  roadRequest?.abort();
  const request = new AbortController();
  roadRequest = request;
  roads.clearLayers();
  notice.textContent = "Loading streets…";
  try {
    let cursor;
    do {
      const query = cursor ? `?cursor=${encodeURIComponent(cursor)}` : "";
      const collection = await api(`/neighborhoods/${id}/roads${query}`, { signal: request.signal });
      if (request.signal.aborted) return;
      roads.addData(collection);
      cursor = collection.nextCursor;
    } while (cursor);
    notice.textContent = "";
  } catch (error) {
    if (!request.signal.aborted) notice.textContent = error.message;
  }
}

function setConnected(connected) {
  document.body.classList.toggle("connected", connected);
  element("access").hidden = connected;
  element("disconnect").hidden = !connected;
  areaPicker.disabled = !connected;
  element("locate").disabled = !connected;
  upload.disabled = !connected;
}

async function signIn(credential) {
  const activeSession = ++session;
  token = credential;
  accessNotice.textContent = "Connecting…";
  connect.querySelector("button").disabled = true;
  try {
    const cities = await api("/cities");
    if (activeSession !== session) return;
    cityId = cities.items.find((city) => city.slug === "seattle-wa")?.id;
    if (!cityId) throw new Error("Seattle is unavailable on this API.");
    if (!await refreshAreas()) return;
    setConnected(true);
    await choose(neighborhoods.find((area) => area.properties.name === "Capitol Hill")?.id ?? neighborhoods[0]?.id);
  } catch (error) {
    if (activeSession !== session) return;
    token = "";
    accessNotice.textContent = error.message;
  } finally {
    if (activeSession === session) connect.querySelector("button").disabled = false;
  }
}

connect.addEventListener("submit", (event) => {
  event.preventDefault();
  const credential = tokenInput.value.trim();
  tokenInput.value = "";
  if (credential) void signIn(credential);
});
element("disconnect").addEventListener("click", () => {
  session++;
  roadRequest?.abort();
  token = "";
  cityId = "";
  neighborhoods = [];
  currentId = "";
  boundaries.clearLayers();
  roads.clearLayers();
  marker?.remove();
  marker = undefined;
  notice.textContent = "";
  accessNotice.textContent = "";
  connect.querySelector("button").disabled = false;
  areaPicker.replaceChildren(new Option("Choose a neighborhood"));
  syncProgress();
  setConnected(false);
  (connect.hidden ? element("google-sign-in") : tokenInput).focus();
});
areaPicker.addEventListener("change", () => void choose(areaPicker.value));

function inRing(x, y, ring) {
  let inside = false;
  for (let i = 0, j = ring.length - 1; i < ring.length; j = i++) {
    const [xi, yi] = ring[i];
    const [xj, yj] = ring[j];
    if ((yi > y) !== (yj > y) && x < ((xj - xi) * (y - yi)) / (yj - yi) + xi) inside = !inside;
  }
  return inside;
}

element("locate").addEventListener("click", () => {
  if (!navigator.geolocation || !window.isSecureContext) {
    notice.textContent = "Location requires HTTPS or localhost. You can choose a neighborhood above.";
    return;
  }
  const activeSession = session;
  notice.textContent = "Finding your location…";
  navigator.geolocation.getCurrentPosition(({ coords }) => {
    if (activeSession !== session) return;
    const { longitude: lon, latitude: lat } = coords;
    const area = neighborhoods.find(({ geometry }) => geometry.coordinates.some(
      ([outline, ...holes]) => inRing(lon, lat, outline) && !holes.some((hole) => inRing(lon, lat, hole)),
    ));
    marker?.remove();
    if (!area) {
      notice.textContent = "Your location is outside the supported Seattle neighborhoods.";
      return;
    }
    marker = L.circleMarker([lat, lon], {
      radius: 7, color: "#fff", weight: 3, fillColor: "#2579a5", fillOpacity: 1,
    }).addTo(map);
    void choose(area.id, { fit: false });
    map.setView([lat, lon], 15);
  }, () => {
    if (activeSession === session) notice.textContent = "Location unavailable. Try again or choose a neighborhood.";
  }, { timeout: 12000, maximumAge: 30000 });
});

upload.addEventListener("click", () => gpx.click());
gpx.addEventListener("change", async () => {
  const file = gpx.files[0];
  gpx.value = "";
  if (!file) return;
  if (!/\.gpx$/i.test(file.name) || file.size > 25 * 1024 * 1024) {
    notice.textContent = "Choose a .gpx track file no larger than 25 MiB.";
    return;
  }
  const activeSession = session;
  notice.textContent = "Importing your walk…";
  upload.disabled = true;
  try {
    const body = new FormData();
    body.append("file", new Blob([file], { type: "application/gpx+xml" }), file.name);
    const imported = await api("/activity-imports", { method: "POST", body });
    for (let attempt = 0; attempt < 40 && activeSession === session; attempt++) {
      const result = await api(`/activity-imports/${imported.id}`);
      if (activeSession !== session) return;
      if (result.status === "failed") throw new Error("The API could not save this walk. Try importing again.");
      if (result.status === "completed") {
        if (!await refreshAreas()) return;
        await choose(currentId, { fit: false });
        if (activeSession === session) {
          notice.textContent = imported.duplicate ? "This walk was already imported." : "Walk imported. Progress updated.";
        }
        return;
      }
      await new Promise((resolve) => setTimeout(resolve, 750));
    }
    if (activeSession === session) notice.textContent = "Matching is still running. Reconnect to refresh progress.";
  } catch (error) {
    if (activeSession === session) notice.textContent = error.message;
  } finally {
    if (activeSession === session) upload.disabled = false;
  }
});

const googleClientId = document.querySelector('meta[name="google-client-id"]').content;
if (googleClientId) {
  connect.hidden = true;
  const googleButton = element("google-sign-in");
  googleButton.hidden = false;
  const script = document.createElement("script");
  script.src = "https://accounts.google.com/gsi/client";
  script.onload = () => {
    google.accounts.id.initialize({ client_id: googleClientId, callback: ({ credential }) => void signIn(credential) });
    google.accounts.id.renderButton(googleButton, { theme: "outline", size: "large" });
  };
  script.onerror = () => { accessNotice.textContent = "Google Sign-In could not load. Refresh to try again."; };
  document.head.append(script);
}
