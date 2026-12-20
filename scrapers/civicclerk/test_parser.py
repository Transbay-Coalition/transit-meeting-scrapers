"""Run from the repository root with sdk/python on PYTHONPATH (`make test`)."""

import unittest
from pathlib import Path

from emb import StructureError
from runner import load


class CivicClerkTest(unittest.TestCase):
    def setUp(self):
        self.parser = load(Path(__file__).with_name("parser.py"),
                           {"tenant": "test-city", "categories": [12]})
        self.event = dict(id=123, categoryId=12, categoryName="Council",
                          eventName="Regular meeting", startDateTime="2026-05-12T17:30:00Z",
                          publishedFiles=[], hasMedia=True)

    def test_portal_and_external_recordings(self):
        meeting = self.parser["detail"](self.event)
        portal = "https://test-city.portal.civicclerk.com/event/123"
        self.assertEqual(meeting.source_url, portal + "/overview")
        self.assertEqual(meeting.documents[0].href, portal + "/media")
        self.assertEqual(meeting.start.local.hour, 17)
        external = "https://example.org/recording"
        self.event["externalMediaUrl"] = external
        self.assertEqual(self.parser["detail"](self.event).documents[0].href, external)

    def test_row_is_inline_and_matches_detail(self):
        stream = "/v1/Meetings/GetMeetingFileStream(fileId=7,plainText=false)"
        self.event.update(
            eventName="CANCELLED Regular meeting",
            eventLocation=dict(address1="1 Main St", city="Test City", state="CA", zipCode="90000"),
            publishedFiles=[dict(fileId=7, type="Agenda", name="Agenda", streamUrl=None)])
        listing = self.parser["listing"](dict(items=[self.event], hasMore=False))
        row = listing.meetings[0]
        self.assertEqual((row.detail, row.key, row.body, row.page), ("", "/v1/Events/123", "Council", "/v1/Events/123"))
        self.event["publishedFiles"][0]["streamUrl"] = "https://test-city.api.civicclerk.com" + stream
        page = self.parser["detail"](self.event)
        self.assertEqual(page.page, "")
        self.assertEqual(row.documents[0].href, stream)
        self.assertEqual(page.documents[0].href.removeprefix("https://test-city.api.civicclerk.com"), stream)
        for name in ("title", "start", "location", "cancelled", "source_url"):
            self.assertEqual(getattr(row, name), getattr(page, name), name)
        self.assertEqual([(d.key, d.label, d.title) for d in row.documents],
                         [(d.key, d.label, d.title) for d in page.documents])
        self.assertTrue(row.cancelled)
        self.assertEqual(row.location, "1 Main St, Test City, CA 90000")
        self.assertEqual(row.documents[1].href, "https://test-city.portal.civicclerk.com/event/123/media")

    def test_row_without_files_or_media_flag_is_a_problem(self):
        for missing in ("publishedFiles", "hasMedia"):
            row = dict(self.event)
            del row[missing]
            listing = self.parser["listing"](dict(items=[self.event, row], hasMore=False))
            self.assertEqual(len(listing.meetings), 1)
            self.assertEqual([p.row for p in listing.problems], [2], missing)

    def test_wrong_category(self):
        self.event["categoryId"] = 13
        with self.assertRaisesRegex(StructureError, "category 13"):
            self.parser["listing"](dict(items=[self.event], hasMore=False))
        with self.assertRaisesRegex(StructureError, "category 13"):
            self.parser["detail"](self.event)


if __name__ == "__main__":
    unittest.main()
