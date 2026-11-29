from pathlib import Path
from tempfile import TemporaryDirectory
import unittest
from unittest.mock import patch

from build_seattle_dataset import eligible, has_sidewalk
from refresh_geo_areas import refresh


class WalkingEligibilityTests(unittest.TestCase):
    def test_includes_public_paths_and_streets(self):
        for highway in ("footway", "path", "steps", "pedestrian", "residential", "service"):
            with self.subTest(highway=highway):
                self.assertTrue(eligible({"highway": highway}))

    def test_keeps_separate_sidewalk_on_street_coverage(self):
        street = {"highway": "residential", "foot": "use_sidepath", "sidewalk:right": "separate"}
        self.assertTrue(eligible(street))
        self.assertTrue(has_sidewalk(street))
        self.assertFalse(eligible({"highway": "footway", "footway": "sidewalk"}))

    def test_sidewalk_tags_and_pedestrian_restrictions(self):
        self.assertTrue(has_sidewalk({"sidewalk": "left"}))
        self.assertFalse(has_sidewalk({"sidewalk": "left", "sidewalk:left": "no"}))
        self.assertFalse(has_sidewalk({}))
        for tags in (
            {"highway": "motorway_link", "sidewalk": "both"},
            {"highway": "primary", "motorroad": "yes"},
            {"highway": "path", "foot": "no"},
            {"highway": "service", "access": "private"},
        ):
            with self.subTest(tags=tags):
                self.assertFalse(eligible(tags))


class RefreshTests(unittest.TestCase):
    def test_skips_unchanged_sources_and_retains_candidate_on_failed_build(self):
        with TemporaryDirectory() as directory:
            root = Path(directory)
            sources = root / "sources"
            sources.mkdir()
            output = root / "output"
            output.mkdir()
            boundaries = sources / "boundaries"
            roads = sources / "roads"
            boundaries.write_text("{}")
            roads.write_bytes(b"first road revision")
            area = {
                "slug": "other-city", "boundaryURL": boundaries.as_uri(), "roadURL": roads.as_uri(),
                "boundaryIdProperty": "id", "boundaryNameProperty": "name",
            }

            def dataset(*args, **kwargs):
                return {"roadDataRevision": args[2], "neighborhoods": [{}], "roads": [{}]}

            with patch("refresh_geo_areas.build", side_effect=dataset) as build:
                refresh(area, output, root / "baselines")
                candidate = output / "other-city.json.gz"
                published = candidate.read_bytes()
                refresh(area, output, root / "baselines")
                build.assert_called_once()
                self.assertEqual(published, candidate.read_bytes())
                self.assertEqual(build.call_args.kwargs["area_slug"], "other-city")

            roads.write_bytes(b"updated road revision")
            with patch("refresh_geo_areas.build", side_effect=ValueError("bad data")):
                with self.assertRaisesRegex(ValueError, "bad data"):
                    refresh(area, output, root / "baselines")
            self.assertEqual(published, candidate.read_bytes())


if __name__ == "__main__":
    unittest.main()
