# Seattle map snapshot

The embedded `seattle.json.gz` contains 53 Community Reporting Areas and 146,354 walkable OpenStreetMap street and path segments. The server reads this snapshot at startup. The mobile map draws these vector overlays directly, without fetching public map tiles. Standalone walking paths count toward exploration. Sidewalks mapped as separate ways
use the street centerline for coverage. The sidewalk map filter relies on sidewalk tags attached to the street.

| Data | Revision | Source SHA-256 |
| --- | --- | --- |
| City of Seattle Community Reporting Areas | `seattle-cra-acs5y10` | `bec8bb8787ee4715fd82ab44da51f978ccaa272e344a02fec8172c5f8b315c37` |
| OpenStreetMap roads | `bbbike-seattle-cd2f63becf6f-walking-v2` | `cd2f63becf6fab04993317639ab74eee6e6883064d12c9a0e2b09370a8b78300` |

The boundary source is the City of Seattle Office of Planning and Community Development. Road data is © OpenStreetMap contributors, available under the Open Database License (ODbL) 1.0 and obtained from BBBike. The repository’s MIT license applies to the application code. [Seattle CRA data](https://services.arcgis.com/ZOyb2t4B0UYuYNYH/arcgis/rest/services/Community_Reporting_Areas_ACS5Y10/FeatureServer) · [OpenStreetMap copyright](https://www.openstreetmap.org/copyright) · [BBBike Seattle extracts](https://download.bbbike.org/osm/bbbike/Seattle/)

## Regenerate

From the repository root, use Python 3.13 in a virtual environment. Use new revision identifiers if the inputs change. Pass the currently deployed snapshot as the coverage baseline. Coverage carries forward for segment IDs whose geometry and length are unchanged. Activity history is retained.

```sh
pip install osmium==4.3.2 shapely==2.2.0 pyproj==3.8.0
curl -fL 'https://services.arcgis.com/ZOyb2t4B0UYuYNYH/arcgis/rest/services/Community_Reporting_Areas_ACS5Y10/FeatureServer/0/query?where=1%3D1&outFields=*&outSR=4326&f=geojson' -o seattle-cra.geojson
curl -fL https://download.bbbike.org/osm/bbbike/Seattle/Seattle.osm.pbf -o seattle.osm.pbf
python scripts/build_seattle_dataset.py seattle-cra.geojson seattle.osm.pbf \
  apps/api/cmd/server/assets/seattle.json.gz \
  --previous-snapshot /path/to/current-seattle.json.gz \
  --road-revision bbbike-seattle-cd2f63becf6f-walking-v2 \
  --boundary-revision seattle-cra-acs5y10
```

The source download URLs can serve updated data. Compare the source hashes before reusing the revision identifiers above.

The web app's overview uses a smaller, geometry-only basemap derived from the same road snapshot. After rebuilding the snapshot, run `python scripts/build_map_context.py` from the repository root to refresh it.

## Weekly refresh

The Helm chart enables the CronJob by default and runs it every Monday at 04:00 UTC.
By default it uses the API image repository with a `-geo-refresh` suffix, the same tag,
and a 2 GiB PVC provisioned by the cluster's default StorageClass. Set
`geoRefresh.image` to override the refresh image, including when the API uses a digest.
Set `geoRefresh.existingClaim` to reuse a PVC in the release namespace or
`geoRefresh.enabled=false` to disable the CronJob.
The job downloads the configured GeoJSON and OSM PBF sources, compares content-derived
revisions, and replaces each candidate `<slug>.json.gz` atomically after a successful build.
Failed downloads and builds leave the previous candidate in place. The job’s logs show
updates, unchanged sources, and failures.

Add entries to `geoRefresh.areas` with a unique slug, a WGS84 GeoJSON boundary URL,
an OSM PBF URL, and the boundary ID and name property keys. Helm replaces the whole
list when overriding it, so include Seattle in the override if it should remain enabled.
Future areas can generate datasets using the same job. The API and web map currently serve Seattle.

Each refresh image bundles the Seattle snapshot from its source revision as the coverage
baseline. Use an image built from the deployed API's source revision so candidate coverage
lineage starts from the serving dataset. Review candidates before promoting them. To promote
Seattle, replace the embedded asset, regenerate the web map context, and build and deploy the
API, frontend, and refresh images from that revision.
