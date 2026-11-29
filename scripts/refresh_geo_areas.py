"""Build candidate map snapshots for configured geographic areas."""

import argparse
import gzip
from hashlib import sha256
import json
from pathlib import Path
import re
import shutil
from tempfile import TemporaryDirectory
from urllib.request import urlopen

from build_seattle_dataset import build, carry_forward_coverage


def download(url, destination):
    with urlopen(url, timeout=60) as response, destination.open("wb") as output:
        shutil.copyfileobj(response, output)
    with destination.open("rb") as source:
        return sha256_file(source)


def sha256_file(source):
    digest = sha256()
    for chunk in iter(lambda: source.read(1024 * 1024), b""):
        digest.update(chunk)
    return digest.hexdigest()


def read_snapshot(path):
    if not path.exists():
        return {}
    with gzip.open(path, "rt") as source:
        return json.load(source)


def refresh(area, output, baselines):
    slug = area["slug"]
    if not re.fullmatch(r"[a-z0-9]+(?:-[a-z0-9]+)*", slug):
        raise ValueError(f"invalid area slug {slug!r}")
    candidate = output / f"{slug}.json.gz"
    baseline = read_snapshot(baselines / candidate.name)
    with TemporaryDirectory(prefix=f".{slug}-", dir=output) as directory:
        work = Path(directory)
        boundaries, roads = work / "boundaries.geojson", work / "roads.osm.pbf"
        boundary_hash = download(area["boundaryURL"], boundaries)
        road_hash = download(area["roadURL"], roads)
        id_property = area["boundaryIdProperty"]
        name_property = area["boundaryNameProperty"]
        boundary_key = json.dumps([boundary_hash, id_property, name_property]).encode()
        boundary_revision = f"{slug}-{sha256(boundary_key).hexdigest()[:16]}"
        builder_hash = sha256(Path(__file__).with_name("build_seattle_dataset.py").read_bytes()).hexdigest()
        revision_key = f"{road_hash}/{boundary_revision}/{builder_hash}".encode()
        road_revision = f"{slug}-{sha256(revision_key).hexdigest()[:16]}"
        previous_revision = baseline.get("roadDataRevision")
        existing = read_snapshot(candidate)
        existing_ancestors = existing.get("ancestorRoadDataRevisions", [])
        existing_baseline = existing_ancestors[-1] if existing_ancestors else None
        if (previous_revision == road_revision or
                (existing.get("roadDataRevision") == road_revision and existing_baseline == previous_revision)):
            print(f"{slug}: sources unchanged", flush=True)
            return

        dataset = build(boundaries, roads, road_revision, boundary_revision, area_slug=slug,
                        boundary_id_property=id_property, boundary_name_property=name_property)
        if not dataset["neighborhoods"] or not dataset["roads"]:
            raise ValueError(f"{slug}: dataset has no neighborhoods or walking segments")
        if baseline:
            carry_forward_coverage(dataset, baseline)
        temporary = work / candidate.name
        temporary.write_bytes(gzip.compress(json.dumps(dataset, separators=(",", ":")).encode(), mtime=0))
        temporary.replace(candidate)
        print(f"{slug}: published {road_revision} with {len(dataset['roads'])} segments", flush=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("config", type=Path)
    parser.add_argument("output", type=Path)
    parser.add_argument("baselines", type=Path)
    args = parser.parse_args()
    areas = json.loads(args.config.read_text())
    slugs = [area["slug"] for area in areas]
    if not slugs or len(set(slugs)) != len(slugs):
        parser.error("configure at least one area with a unique slug")
    args.output.mkdir(parents=True, exist_ok=True)
    failed = False
    for area in areas:
        try:
            refresh(area, args.output, args.baselines)
        except Exception as error:
            print(f"{area['slug']}: {error}", flush=True)
            failed = True
    return int(failed)


if __name__ == "__main__":
    raise SystemExit(main())
