"""Run from the repository root with sdk/python on PYTHONPATH (`make test`)."""

import unittest
from dataclasses import asdict
from pathlib import Path
from urllib.parse import urljoin

from bs4 import BeautifulSoup

from runner import load

FIXTURES = Path(__file__).parents[2] / "sources" / "berkeley" / "fixtures"
BASE = "https://berkeleyca.gov/your-government/city-council/city-council-agendas"


def page(name):
    return BeautifulSoup((FIXTURES / name).read_text(encoding="utf-8"), "html.parser")


def resolved(documents):
    return [dict(asdict(d), href=urljoin(BASE, d.href)) for d in documents]


class BerkeleyCouncilTest(unittest.TestCase):
    def setUp(self):
        self.parser = load(Path(__file__).with_name("parser.py"))
        self.rows = {m.detail.rsplit("/", 1)[-1]: m
                     for m in self.parser["council"](page("council_index.html")).meetings}

    def test_row_names_the_meeting_page_documents(self):
        # Each saved meeting page against its index row: same keys, URLs and
        # fields, so a row's documents never conflict with its page's.
        for name, slug in (
            ("council_2026_12_15.html", "city-council-2026-12-15"),
            ("council_2026_12_15_special.html", "city-council-2026-12-15-0"),
            ("council_2026_11_17.html", "city-council-2026-11-17"),
            ("council_2026_11_12_cancelled.html", "city-council-2026-11-12"),
            ("council_2021_01_19_closed.html", "city-council-2021-01-19-1"),
        ):
            with self.subTest(name):
                row = self.rows[slug].documents
                self.assertTrue(row)
                self.assertEqual(resolved(row), resolved(self.parser["detail"](page(name)).documents))

    def test_row_documents(self):
        docs = {d.key: d for d in self.rows["city-council-2021-01-19-1"].documents}
        self.assertEqual(sorted(docs), ["agenda-packet", "audio-mp3", "minutes", "video-mp4", "video-stream"])
        self.assertEqual(docs["minutes"].href,
                         "/sites/default/files/city-council-meetings/01-19-Special-Closed-Minutes-Council-PUBLIC.pdf")
        self.assertTrue(docs["audio-mp3"].external)
        self.assertEqual(docs["video-stream"].kind, "video")


if __name__ == "__main__":
    unittest.main()
