import { useEffect, useRef } from "react";
import L from "leaflet";
import type { FeatureCollection, MultiLineString, Position } from "geojson";
import { errorMessage, roadPage, type Neighborhood, type Road, type RoadStatus } from "./api";
import { formatPercent } from "./LiveViewControls";
import "leaflet/dist/leaflet.css";

const roadColors: Record<RoadStatus, string> = {
  completed: "#1e4a36", partial: "#d78342", unvisited: "#a8b5ae",
};

export type MapView = { id?: string; center?: L.LatLngTuple; zoom?: number; preview?: boolean };

const GROUPED_ZOOM = 11;

function createMap(container: HTMLDivElement) {
  const map = L.map(container, { zoomControl: false, preferCanvas: true, minZoom: 9, maxZoom: 19, zoomAnimation: false, zoomSnap: .25 })
    .setView([47.6167, -122.321], 12);
  L.control.zoom({ position: "topright" }).addTo(map);
  map.attributionControl.setPrefix(false);
  map.attributionControl.addAttribution('<a href="https://www.openstreetmap.org/copyright">© OpenStreetMap contributors</a> · City of Seattle CRA');
  const boundaries = L.geoJSON<Neighborhood["properties"], Neighborhood["geometry"]>().addTo(map);
  const roadPane = map.createPane("roads");
  roadPane.style.zIndex = "410";
  const contextPane = map.createPane("context");
  contextPane.style.zIndex = "405";
  contextPane.style.pointerEvents = "none";
  const context = L.geoJSON<unknown, MultiLineString>(undefined, {
    pane: "context", interactive: false, style: { color: "#a8b5ae", weight: 1.5, opacity: .55 },
  }).addTo(map);
  const roads = L.geoJSON<Road["properties"], Road["geometry"]>(undefined, {
    pane: "roads",
    style: (feature) => {
      const status = feature?.properties.status ?? "unvisited";
      return { color: roadColors[status], weight: status === "unvisited" ? 1.25 : 3, opacity: .82 };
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
  return { map, boundaries, context, roads, location, progressPins };
}

type Props = {
  areas: Neighborhood[];
  view: MapView;
  homeId?: string;
  grouped: boolean;
  sidewalksOnly: boolean;
  location: L.LatLngTuple | null;
  onSelect: (id: string) => void;
  onExploreRegion: (center: L.LatLngTuple, zoom: number) => void;
  onGrouped: (grouped: boolean) => void;
  onStatus: (status: string) => void;
};

export function StreetMap({ areas, view, homeId, grouped, sidewalksOnly, location, onSelect, onExploreRegion, onGrouped, onStatus }: Props) {
  const container = useRef<HTMLDivElement>(null);
  const layers = useRef<ReturnType<typeof createMap> | null>(null);
  const selectedId = view.id;
  const areasAvailable = areas.length > 0;

  useEffect(() => {
    const element = container.current!;
    const state = createMap(element);
    layers.current = state;
    const controller = new AbortController();
    void fetch(new URL("./seattle-map-context.json", import.meta.url), { signal: controller.signal }).then(async (response) => {
      if (!response.ok) return;
      const geometry: MultiLineString = await response.json();
      if (!controller.signal.aborted) state.context.addData(geometry);
    }).catch(() => {
      // Neighborhoods and tracked roads can still render if the context asset is unavailable.
    });
    const observer = new ResizeObserver(() => state.map.invalidateSize({ pan: false }));
    observer.observe(element);
    return () => {
      controller.abort();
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
    layers.current!.boundaries.setStyle((feature) => {
      const selected = (!grouped || view.preview) && feature?.id === selectedId;
      return {
        color: selected ? "#10261c" : "#a8b5ae",
        weight: selected ? (view.preview ? 3 : 2) : grouped ? 0 : 1,
        fillColor: selected ? "#e0ebce" : "#e5ece7",
        fillOpacity: 1,
        dashArray: selected && !view.preview ? "6 5" : undefined,
      };
    });
  }, [areas, grouped, selectedId, view.preview]);

  useEffect(() => {
    const { map, boundaries, progressPins } = layers.current!;
    const drawPins = () => {
      const grouped = map.getZoom() <= GROUPED_ZOOM;
      onGrouped(grouped);
      progressPins.clearLayers();
      const entries = boundaries.getLayers().flatMap((layer) => {
        if (!(layer instanceof L.Polygon) || !layer.getBounds().isValid()) return [];
        const area = areas.find(({ id }) => id === layer.feature?.id);
        return area ? [{ area, polygon: layer, center: layer.getCenter() }] : [];
      });

      if (grouped && !view.preview) {
        const regions = new Map<string, typeof entries>();
        for (const entry of entries) {
          const { lat, lng } = entry.center;
          const name = lat >= 47.655 ? "North Seattle" : lng < -122.36
            ? "West Seattle" : lat < 47.59 ? "South Seattle" : "Central Seattle";
          const region = regions.get(name) ?? [];
          region.push(entry);
          regions.set(name, region);
        }
        for (const [name, region] of regions) {
          const bounds = L.latLngBounds(region.map(({ center }) => center));
          const explored = region.reduce((sum, { area }) => sum + area.properties.exploredLengthM, 0);
          const eligible = region.reduce((sum, { area }) => sum + area.properties.totalEligibleLengthM, 0);
          addProgressPin(progressPins, bounds.getCenter(), name, eligible ? 100 * explored / eligible : 0,
            "group", () => {
              const { lat, lng } = bounds.getCenter();
              onExploreRegion([lat, lng], Math.max(13, map.getBoundsZoom(bounds, false, L.point(32, 170))));
            });
        }
        return;
      }

      if (selectedId && !view.preview) return;
      const occupied: L.Point[] = [];
      entries.sort((a, b) => Number(b.area.id === homeId) - Number(a.area.id === homeId)
        || b.area.properties.completionPercent - a.area.properties.completionPercent);
      for (const { area, center } of entries) {
        if (view.preview && area.id !== selectedId) continue;
        const point = map.latLngToContainerPoint(center);
        const { x, y } = map.getSize();
        if (!view.preview && (point.x < 45 || point.x > x - 45 || point.y < 132 || point.y > y - 85)) continue;
        if (occupied.some((other) => Math.abs(point.x - other.x) < 86 && Math.abs(point.y - other.y) < 50)) continue;
        occupied.push(point);
        addProgressPin(progressPins, center, area.properties.name, area.properties.completionPercent,
          area.id === selectedId || area.id === homeId ? "active" : "default",
          view.preview ? undefined : () => onSelect(area.id));
      }
    };
    drawPins();
    map.on("moveend", drawPins);
    return () => { map.off("moveend", drawPins); };
  }, [areas, selectedId, view.preview, homeId, onSelect, onExploreRegion, onGrouped]);

  useEffect(() => {
    if (!areasAvailable) return;
    const { map, boundaries } = layers.current!;
    if (view.center) {
      map.setView(view.center, view.zoom ?? 15, { animate: false });
      return;
    }
    if (!view.id) {
      map.setView([47.6167, -122.329], 12.75, { animate: false });
      return;
    }
    const area = boundaries.getLayers().find(
      (layer) => layer instanceof L.Polygon && layer.feature?.id === view.id,
    );
    if (area instanceof L.Polygon && area.getBounds().isValid()) {
      const height = map.getSize().y;
      map.fitBounds(area.getBounds(), {
        paddingTopLeft: [24, 96],
        paddingBottomRight: [24, view.preview ? Math.min(282, height * .55) : 92],
        maxZoom: 16,
        animate: false,
      });
    }
  }, [view, areasAvailable]);

  useEffect(() => {
    const group = layers.current!.location;
    group.clearLayers();
    if (location) {
      L.circleMarker(location, { pane: "location", radius: 17, stroke: false, fillColor: "#d7f27a", fillOpacity: .35 }).addTo(group);
      L.circleMarker(location, {
        pane: "location", radius: 8, color: "#fff", weight: 2, fillColor: "#10261c", fillOpacity: 1,
      }).addTo(group);
    }
  }, [location]);

  useEffect(() => {
    const { roads, context, map } = layers.current!;
    if (sidewalksOnly) context.remove();
    else context.addTo(map);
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
          const page = await roadPage(id, cursor, signal);
          if (signal.aborted) return;
          roads.addData(sidewalksOnly
            ? { ...page, features: page.features.filter(({ properties }) => properties.hasSidewalk) }
            : page);
          cursor = page.nextCursor;
        } while (cursor);
        onStatus("");
      } catch (error) {
        if (!signal.aborted) onStatus(errorMessage(error));
      }
    }
    void loadRoads();
    return () => controller.abort();
  }, [selectedId, areas, sidewalksOnly, onStatus]);

  return <div id="map" ref={container} tabIndex={0} aria-label="Interactive map" />;
}

function addProgressPin(
  group: L.LayerGroup, center: L.LatLng, name: string, completion: number,
  variant: "default" | "active" | "group", onClick?: () => void,
) {
  const bubble = document.createElement(onClick ? "button" : "span");
  bubble.className = "neighborhood-progress-bubble";
  const percent = formatPercent(completion);
  bubble.textContent = percent;
  bubble.setAttribute("aria-label", `${name}: ${percent} complete`);
  if (bubble instanceof HTMLButtonElement) {
    bubble.type = "button";
    L.DomEvent.disableClickPropagation(bubble);
    bubble.addEventListener("click", onClick!);
  } else {
    bubble.setAttribute("role", "img");
  }
  if (variant === "group") {
    const label = document.createElement("small");
    label.textContent = name;
    bubble.append(label);
  }
  const size: L.PointTuple = variant === "group" ? [118, 58] : [variant === "active" ? 92 : 74, 48];
  L.marker(center, {
    interactive: !!onClick,
    keyboard: false,
    icon: L.divIcon({
      className: `neighborhood-progress-pin pin-${variant}`,
      html: bubble,
      iconSize: size,
      iconAnchor: [size[0] / 2, variant === "group" ? size[1] / 2 : size[1]],
    }),
  }).addTo(group);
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
