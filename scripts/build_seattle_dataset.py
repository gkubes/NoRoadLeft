"""Build the versioned Seattle map snapshot from local CRA GeoJSON and OSM PBF."""

import argparse
from collections import Counter
import gzip
import json
from pathlib import Path
from uuid import NAMESPACE_URL, uuid5

import osmium
from pyproj import Geod
from shapely import STRtree, make_valid
from shapely.geometry import LineString, MultiPolygon, mapping, shape


def stable_id(kind, key):
    return str(uuid5(NAMESPACE_URL, f"noroadleft/seattle/{kind}/{key}"))


def parts(geometry, kind):
    if geometry.geom_type == kind and not geometry.is_empty:
        yield geometry
    elif hasattr(geometry, "geoms"):
        for child in geometry.geoms:
            yield from parts(child, kind)


def eligible(tags):
    highway = tags.get("highway")
    denied = {"no", "private", "customers", "delivery"}
    if tags.get("foot") in denied:
        return False
    if tags.get("access") in denied and tags.get("foot") not in {"yes", "designated", "permissive"}:
        return False
    if highway == "service":
        return bool(tags.get("name")) and tags.get("service") not in {"parking_aisle", "driveway"}
    return highway in {
        "primary", "secondary", "tertiary", "unclassified",
        "residential", "living_street", "pedestrian",
    }


class StreetCollector(osmium.SimpleHandler):
    def __init__(self, bounds):
        super().__init__()
        self.bounds = bounds
        self.ways = []
        self.node_uses = Counter()

    def way(self, way):
        if not eligible(way.tags) or len(way.nodes) < 2 or not all(n.location.valid() for n in way.nodes):
            return
        nodes = [(n.ref, (n.lon, n.lat)) for n in way.nodes]
        west, south, east, north = self.bounds
        if (max(p[0] for _, p in nodes) < west or min(p[0] for _, p in nodes) > east
                or max(p[1] for _, p in nodes) < south or min(p[1] for _, p in nodes) > north):
            return
        self.ways.append((way.id, way.version, way.tags.get("name", ""), way.tags["highway"], nodes))
        self.node_uses.update(ref for ref, _ in nodes)


def build(boundary_file, pbf_file, road_revision, boundary_revision):
    neighborhoods = []
    polygons = []
    source = json.loads(boundary_file.read_text())
    for feature in sorted(source["features"], key=lambda item: item["properties"]["CRA_NO"]):
        properties = feature["properties"]
        key = properties["CRA_NO"]
        name = properties["GEN_ALIAS"]
        polygon = MultiPolygon(list(parts(make_valid(shape(feature["geometry"])), "Polygon")))
        polygons.append(polygon)
        neighborhoods.append({
            "id": "018f72ee-4d7a-7000-8000-000000000053" if name == "Capitol Hill" else stable_id("cra", key),
            "sourceId": str(key), "name": name, "coordinates": mapping(polygon)["coordinates"],
        })

    bounds = MultiPolygon([polygon for area in polygons for polygon in area.geoms]).bounds
    collector = StreetCollector(bounds)
    collector.apply_file(str(pbf_file), locations=True)
    area_index = STRtree(polygons)
    geod = Geod(ellps="WGS84")
    roads = {}
    for way_id, version, name, road_class, nodes in collector.ways:
        first = 0
        for last in range(1, len(nodes)):
            if last != len(nodes) - 1 and collector.node_uses[nodes[last][0]] < 2:
                continue
            start_ref, end_ref = nodes[first][0], nodes[last][0]
            line = LineString([point for _, point in nodes[first:last + 1]])
            first = last
            for index in area_index.query(line, predicate="intersects"):
                for segment in parts(line.intersection(polygons[index]), "LineString"):
                    coordinates = tuple((round(x, 8), round(y, 8)) for x, y in segment.coords)
                    coordinates = min(coordinates, coordinates[::-1])
                    length = round(geod.line_length(*zip(*coordinates)), 3)
                    if length <= 0:
                        continue
                    endpoints = sorted((start_ref, end_ref))
                    key = (way_id, endpoints, coordinates[0], coordinates[-1])
                    road_id = stable_id("road", json.dumps(key, separators=(",", ":")))
                    road = roads.setdefault(road_id, {
                        "id": road_id, "wayId": way_id, "wayVersion": version,
                        "name": name, "class": road_class, "coordinates": coordinates,
                        "lengthM": length, "neighborhoodIds": [],
                    })
                    area_id = neighborhoods[index]["id"]
                    if area_id not in road["neighborhoodIds"]:
                        road["neighborhoodIds"].append(area_id)
    return {
        "roadDataRevision": road_revision,
        "boundaryDataRevision": boundary_revision,
        "neighborhoods": neighborhoods,
        "roads": sorted(roads.values(), key=lambda road: road["id"]),
    }


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("boundaries", type=Path)
    parser.add_argument("roads", type=Path)
    parser.add_argument("output", type=Path)
    parser.add_argument("--road-revision", required=True)
    parser.add_argument("--boundary-revision", required=True)
    args = parser.parse_args()
    dataset = build(args.boundaries, args.roads, args.road_revision, args.boundary_revision)
    args.output.write_bytes(gzip.compress(json.dumps(dataset, separators=(",", ":")).encode(), mtime=0))
    print(f"{len(dataset['neighborhoods'])} neighborhoods, {len(dataset['roads'])} road segments")


if __name__ == "__main__":
    main()
