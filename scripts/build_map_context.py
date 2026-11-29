"""Build the lightweight Map basemap from the bundled Seattle snapshot."""

import gzip
import json
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
ARTERIALS = {"primary", "secondary", "tertiary"}

with gzip.open(ROOT / "apps/api/cmd/server/assets/seattle.json.gz", "rt") as source:
    snapshot = json.load(source)

coordinates = [
    [[round(lon, 5), round(lat, 5)] for lon, lat in road["coordinates"]]
    for road in snapshot["roads"]
    if road["class"] in ARTERIALS
]
context = {"type": "MultiLineString", "coordinates": coordinates}
(ROOT / "apps/web/src/seattle-map-context.json").write_text(
    json.dumps(context, separators=(",", ":")) + "\n", encoding="utf-8"
)
