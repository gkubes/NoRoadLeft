# Seattle map snapshot

The embedded `seattle.json.gz` contains 53 Community Reporting Areas and 37,334 walkable OpenStreetMap road segments. The server reads this snapshot at startup. The mobile map draws these vector overlays directly, without fetching public map tiles.

| Data | Revision | Source SHA-256 |
| --- | --- | --- |
| City of Seattle Community Reporting Areas | `seattle-cra-acs5y10` | `bec8bb8787ee4715fd82ab44da51f978ccaa272e344a02fec8172c5f8b315c37` |
| OpenStreetMap roads | `bbbike-seattle-2026-11-21-eligibility-v1` | `f3a6581e68bca74d2d1951c557eadda953dc32be94d5463bfe91c637944ad994` |

The boundary source is the City of Seattle Office of Planning and Community Development. Road data is © OpenStreetMap contributors, available under the Open Database License (ODbL) 1.0 and obtained from BBBike. The repository’s MIT license applies to the application code. [Seattle CRA data](https://services.arcgis.com/ZOyb2t4B0UYuYNYH/arcgis/rest/services/Community_Reporting_Areas_ACS5Y10/FeatureServer) · [OpenStreetMap copyright](https://www.openstreetmap.org/copyright) · [BBBike Seattle extracts](https://download.bbbike.org/osm/bbbike/Seattle/)

## Regenerate

From the repository root, use Python 3.13 in a virtual environment. Use new revision identifiers if the inputs change. Existing saved coverage is tied to its road-data revision.

```sh
pip install osmium==4.3.2 shapely==2.2.0 pyproj==3.8.0
curl -fL 'https://services.arcgis.com/ZOyb2t4B0UYuYNYH/arcgis/rest/services/Community_Reporting_Areas_ACS5Y10/FeatureServer/0/query?where=1%3D1&outFields=*&outSR=4326&f=geojson' -o seattle-cra.geojson
curl -fL https://download.bbbike.org/osm/bbbike/Seattle/Seattle.osm.pbf -o seattle.osm.pbf
python scripts/build_seattle_dataset.py seattle-cra.geojson seattle.osm.pbf \
  apps/api/cmd/server/assets/seattle.json.gz \
  --road-revision bbbike-seattle-2026-11-21-eligibility-v1 \
  --boundary-revision seattle-cra-acs5y10
```

The source download URLs can serve updated data. Compare the source hashes before reusing the revision identifiers above.

The web app's overview uses a smaller, geometry-only basemap derived from the same road snapshot. After rebuilding the snapshot, run `python scripts/build_map_context.py` from the repository root to refresh it.
