import { useEffect, useRef } from "react";
import L from "leaflet";
import type { FeatureCollection, Position } from "geojson";
import { errorMessage, roadPage, type Neighborhood, type Road, type RoadStatus } from "./api";
import { formatPercent } from "./LiveViewControls";
import "leaflet/dist/leaflet.css";

export const roadColors: Record<RoadStatus, string> = {
  completed: "#34764e", partial: "#b76a25", unvisited: "#798b8d",
};

export type MapView = { id: string; center?: L.LatLngTuple };

function createMap(container: HTMLDivElement) {
  const map = L.map(container, { zoomControl: false, preferCanvas: true, minZoom: 9, maxZoom: 19 })
    .setView([47.6167, -122.321], 12);
  L.control.zoom({ position: "topright" }).addTo(map);
  map.attributionControl.setPrefix(false);
  map.attributionControl.addAttribution('<a href="https://www.openstreetmap.org/copyright">© OpenStreetMap contributors</a> · City of Seattle CRA');
  const boundaries = L.geoJSON<Neighborhood["properties"], Neighborhood["geometry"]>().addTo(map);
  const roadPane = map.createPane("roads");
  roadPane.style.zIndex = "410";
  const roads = L.geoJSON<Road["properties"], Road["geometry"]>(undefined, {
    pane: "roads",
    style: (feature) => {
      const status = feature?.properties.status ?? "unvisited";
      return { color: roadColors[status], weight: status === "unvisited" ? 1.7 : 3.7, opacity: 0.9 };
    },
    onEachFeature: ({ properties }, layer) => {
      const label = document.createElement("span");
      label.textContent = properties.name || "Unnamed road";
      layer.bindTooltip(label, { sticky: true });
    },
  }).addTo(map);
  map.createPane("location").style.zIndex = "420";
  const location = L.layerGroup().addTo(map);
  const progressPins = L.layerGroup().addTo(map);
  return { map, boundaries, roads, location, progressPins };
}

type Props = {
  token: string;
  areas: Neighborhood[];
  view: MapView | null;
  location: L.LatLngTuple | null;
  onSelect: (id: string) => void;
  onStatus: (status: string) => void;
};

export function StreetMap({ token, areas, view, location, onSelect, onStatus }: Props) {
  const container = useRef<HTMLDivElement>(null);
  const layers = useRef<ReturnType<typeof createMap> | null>(null);
  const selectedId = view?.id;

  useEffect(() => {
    const element = container.current!;
    const state = createMap(element);
    layers.current = state;
    const observer = new ResizeObserver(() => state.map.invalidateSize({ pan: false }));
    observer.observe(element);
    return () => {
      observer.disconnect();
      state.map.remove();
      layers.current = null;
    };
  }, []);

  useEffect(() => {
    const boundaries = layers.current!.boundaries;
    boundaries.options.onEachFeature = (feature, layer) => {
      if (typeof feature.id === "string") {
        const id = feature.id;
        layer.on("click", () => onSelect(id));
      }
    };
    const collection: FeatureCollection = { type: "FeatureCollection", features: areas };
    boundaries.clearLayers().addData(collection);
  }, [areas, onSelect]);

  useEffect(() => {
    layers.current!.boundaries.setStyle((feature) => feature?.id === selectedId
      ? { color: "#567e62", weight: 2, fillColor: "#f5f3e4", fillOpacity: .92, dashArray: "6 4" }
      : { color: "#97b2a8", weight: 1, fillColor: "#e5ece6", fillOpacity: .85, dashArray: undefined });
  }, [areas, selectedId]);

  useEffect(() => {
    const { boundaries, progressPins } = layers.current!;
    progressPins.clearLayers();
    const area = areas.find(({ id }) => id === selectedId);
    const polygon = boundaries.getLayers().find(
      (layer) => layer instanceof L.Polygon && layer.feature?.id === selectedId,
    );
    if (!area || !(polygon instanceof L.Polygon) || !polygon.getBounds().isValid()) return;

    const percent = formatPercent(area.properties.completionPercent);
    const bubble = document.createElement("span");
    bubble.className = "neighborhood-progress-bubble";
    bubble.textContent = percent;
    bubble.setAttribute("role", "img");
    bubble.setAttribute("aria-label", `${area.properties.name}: ${percent} complete`);
    L.marker(polygon.getCenter(), {
      interactive: false,
      keyboard: false,
      icon: L.divIcon({
        className: "neighborhood-progress-pin",
        html: bubble,
        iconSize: [112, 72],
        iconAnchor: [56, 72],
      }),
    }).addTo(progressPins);
  }, [areas, selectedId, onSelect]);

  useEffect(() => {
    if (!view) return;
    const { map, boundaries } = layers.current!;
    if (view.center) {
      map.setView(view.center, 15);
      return;
    }
    const area = boundaries.getLayers().find(
      (layer) => layer instanceof L.Polygon && layer.feature?.id === view.id,
    );
    if (area instanceof L.Polygon && area.getBounds().isValid()) {
      map.fitBounds(area.getBounds(), { padding: [35, 55], maxZoom: 16 });
    }
  }, [view]);

  useEffect(() => {
    const group = layers.current!.location;
    group.clearLayers();
    if (location) {
      L.circleMarker(location, {
        pane: "location", radius: 7, color: "#fff", weight: 3, fillColor: "#2579a5", fillOpacity: 1,
      }).addTo(group);
    }
  }, [location]);

  useEffect(() => {
    const roads = layers.current!.roads;
    roads.clearLayers();
    if (!selectedId) return;
    const controller = new AbortController();
    const { signal } = controller;
    const id = selectedId;
    onStatus("Loading streets…");
    async function loadRoads() {
      try {
        let cursor: string | undefined;
        do {
          const page = await roadPage(token, id, cursor, signal);
          if (signal.aborted) return;
          roads.addData(page);
          cursor = page.nextCursor;
        } while (cursor);
        onStatus("");
      } catch (error) {
        if (!signal.aborted) onStatus(errorMessage(error));
      }
    }
    void loadRoads();
    return () => controller.abort();
  }, [token, selectedId, areas, onStatus]);

  return <div id="map" ref={container} tabIndex={0} aria-label="Interactive map" />;
}

function inRing(x: number, y: number, ring: Position[]) {
  let inside = false;
  for (let i = 0, j = ring.length - 1; i < ring.length; j = i++) {
    const [xi, yi] = ring[i];
    const [xj, yj] = ring[j];
    if ((yi > y) !== (yj > y) && x < ((xj - xi) * (y - yi)) / (yj - yi) + xi) inside = !inside;
  }
  return inside;
}

export function neighborhoodAt(areas: Neighborhood[], lat: number, lon: number) {
  return areas.find(({ geometry }) => geometry.coordinates.some(
    ([outline, ...holes]) => inRing(lon, lat, outline) && !holes.some((hole) => inRing(lon, lat, hole)),
  ));
}
