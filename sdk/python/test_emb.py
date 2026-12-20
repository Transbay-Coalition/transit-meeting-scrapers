import json
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

from bs4 import BeautifulSoup

import emb
from emb import (Document, Listing, Meeting, Problem, StructureError, cancelled,
                 cursor_listing, encode, encode_documents, encode_listing, encode_start,
                 field, filename, html_listing, local_iso, local_time, pdf_links,
                 positive_id)
from runner import load, parse, respond

PARSER = """
import emb
from emb import Listing, Meeting

PREFIX = emb.params.get("prefix", "")

def listing(page):
    return Listing([Meeting(title=PREFIX + name, detail=f"/{emb.params['tenant']}/{name}")
                    for name in page])

def council(page):
    return Listing([], skipped=len(emb.params["categories"]))
"""


def linked(name):
    """A row parser's result for a row named `name`; "bad" rows cannot be read."""
    if "bad" in str(name):
        raise StructureError(f"Missing a[href] in {name}")
    return Meeting(title=f"Meeting {name}", detail=f"/m/{name}")


class SDKTest(unittest.TestCase):
    def test_cancelled(self):
        # Shared with the Go SDK's test, so both read the same labels as cancelled.
        path = Path(__file__).resolve().parent.parent / "testdata" / "helpers" / "cancelled.json"
        labels = json.loads(path.read_text(encoding="utf-8"))
        self.assertEqual(set(labels), {"cancelled", "not_cancelled"})
        self.assertTrue(labels["cancelled"] and labels["not_cancelled"])
        for case in labels["cancelled"]:
            self.assertTrue(cancelled(*case), case)
        for case in labels["not_cancelled"]:
            self.assertFalse(cancelled(*case), case)

    def test_json_fields(self):
        self.assertEqual(field({"value": " Test "}, "value"), "Test")
        for value in (True, 0, -1, "1", None):
            with self.assertRaises(StructureError):
                positive_id({"id": value})
        for obj in ({"name": " "}, {}, [], None):
            with self.assertRaises(StructureError):
                field(obj, "name")

    def test_cursor(self):
        for rows in ([], [None], [False], [""]):
            with self.assertRaisesRegex(StructureError, "cursor"):
                cursor_listing(rows, linked, more=True, cursor=lambda row: row)
        last = cursor_listing([], linked, more=False, cursor=lambda row: row)
        self.assertFalse(last.has_next)
        self.assertEqual(last.next_cursor, "")
        self.assertEqual(cursor_listing([7], linked, more=True, cursor=lambda row: row).next_cursor, "7")

    def test_html_rows(self):
        page = BeautifulSoup('<div class="empty"></div><p>Broken</p>', "html.parser")
        with self.assertRaisesRegex(StructureError, "p: none of 1 rows could be parsed; row 1: Expected a Meeting"):
            html_listing(page, rows="p", empty=".empty", parse=lambda row: None)
        with self.assertRaisesRegex(StructureError, "No rows matching li and no empty state"):
            html_listing(page, rows="li", parse=lambda row: None)
        self.assertEqual(html_listing(page, rows="li", empty=".empty", parse=linked).meetings, [])

    def test_row_problems(self):
        """One unreadable row is a problem. The page fails only when no row was kept or skipped."""
        def rows(*names):
            return BeautifulSoup("".join(f"<li>{name}</li>" for name in names), "html.parser")

        def parse(row):
            return linked(row.text)

        result = html_listing(rows("a", "bad", "c", "bad2"), rows="li", parse=parse)
        self.assertEqual([m.detail for m in result.meetings], ["/m/a", "/m/c"])
        self.assertEqual(result.problems, [Problem(2, "Missing a[href] in bad"),
                                           Problem(4, "Missing a[href] in bad2")])
        self.assertEqual(result.skipped, 0)
        # A row that is recognized and excluded is enough to trust the page.
        result = html_listing(rows("other", "bad"), rows="li", parse=parse,
                              include=lambda row: row.text != "other")
        self.assertEqual((result.meetings, result.skipped, result.problems),
                         ([], 1, [Problem(2, "Missing a[href] in bad")]))
        with self.assertRaisesRegex(StructureError, "li: none of 2 rows could be parsed; row 1: Missing"):
            html_listing(rows("bad", "bad2"), rows="li", parse=parse)
        # A result that is not a valid listing row is that row's problem too.
        result = html_listing(rows("a", "b"), rows="li",
                              parse=lambda row: Meeting(title=row.text, detail="/m/a" if row.text == "a" else ""))
        self.assertEqual(result.problems, [Problem(2, "Listing needs a title and a detail URL or key")])
        # include is part of reading the row.
        def include(row):
            if row.text == "bad":
                raise StructureError("Missing body")
            return True
        result = html_listing(rows("a", "bad"), rows="li", parse=parse, include=include)
        self.assertEqual(result.problems, [Problem(2, "Missing body")])
        # The host refuses a problem without a detail, so a bare error gets one.
        def bare(row):
            if row.text == "bad":
                raise StructureError(" ")
            return parse(row)
        result = html_listing(rows("a", "bad"), rows="li", parse=bare)
        self.assertEqual(result.problems, [Problem(2, "structure error")])
        # Anything but a StructureError is a bug in the parser and stops the page.
        with self.assertRaises(KeyError):
            html_listing(rows("a"), rows="li", parse=lambda row: {}["title"])

        result = cursor_listing(["a", "bad", "c"], linked, more=True, cursor=lambda row: row)
        self.assertEqual(([m.detail for m in result.meetings], result.problems, result.next_cursor),
                         (["/m/a", "/m/c"], [Problem(2, "Missing a[href] in bad")], "c"))
        with self.assertRaisesRegex(StructureError, "listing: none of 1 rows could be parsed; row 1"):
            cursor_listing(["bad"], linked, more=False, cursor=lambda row: row)

    def test_filtered_listings(self):
        page = BeautifulSoup('<li>Other</li><a rel="next">Next</a>', "html.parser")
        result = html_listing(page, rows="li", next="a", parse=self.fail,
                              include=lambda row: row.text == "Council")
        self.assertEqual((result.meetings, result.skipped, result.has_next), ([], 1, True))
        result = cursor_listing([1, 2], linked, more=True, cursor=lambda row: row,
                                include=lambda row: row == 1)
        self.assertEqual(([m.detail for m in result.meetings], result.skipped, result.next_cursor),
                         (["/m/1"], 1, "2"))

    def test_times(self):
        start = local_iso("2026-12-01T18:30:00.001")
        self.assertEqual(start.label, "Tuesday, December 1, 2026 at 6:30 PM")
        label = "December 1, 2026 | 6:30pm"
        visible = local_time(label, "%B %d, %Y | %I:%M %p")
        self.assertEqual(visible.label, label)
        self.assertEqual(visible.local, start.local.replace(microsecond=0))
        for bad in ("2026-12-01", "2026-12-01T18:30:00Z", "2026-12-01T18:30:00-08:00"):
            with self.assertRaises(StructureError):
                local_iso(bad)

    def test_stages(self):
        row = encode(Meeting(key="42", title="Town", documents=[]), listing=True)
        self.assertEqual(row["inline_detail"]["documents"], [])
        for invalid in (Meeting(title="Town"), Meeting(title="Town", key="42"),
                        Meeting(title=" ", detail="/42"), Meeting(title="Town", key=" "),
                        Meeting(title="Town", detail="/42", source_url="/42"),
                        Meeting(title="Town", detail="/42", attachments_url="/42/files")):
            with self.assertRaises(StructureError):
                encode(invalid, listing=True)
        # A row with a page of its own may carry the documents the listing publishes.
        agenda = Document("agenda", "/42-agenda.pdf", "Agenda")
        row = encode(Meeting(title="Town", detail="/42", documents=[agenda]), listing=True)
        self.assertEqual([doc["key"] for doc in row["documents"]], ["agenda"])
        self.assertNotIn("inline_detail", row)
        for none in (None, []):
            self.assertNotIn("documents", encode(Meeting(title="Town", detail="/42", documents=none), listing=True))
        with self.assertRaises(StructureError):
            encode(Meeting(detail="/42", documents=[]), listing=False)
        self.assertEqual(encode(Meeting(documents=[]), listing=False)["title"], "")
        linked = encode(Meeting(title="Town", detail="/town", key="42"), listing=True)
        self.assertEqual((linked["key"], linked["detail"]), ("42", "/town"))

    def test_documents(self):
        self.assertEqual(encode_documents([Document("a", "/a")]), [dict(
            key="a", href="/a", label="", title="", content_type="", external=False, kind="",
            item="", change_token="")])
        for bad in (Document("", "/a", "Agenda"), Document("a", " ", "Agenda"),
                    Document("a", "/a", "Agenda", kind="made_up"), "agenda.pdf"):
            with self.assertRaises(StructureError):
                encode_documents([bad])

    def test_kinds_match_the_schema(self):
        schema = Path(__file__).resolve().parents[2] / "docs" / "schema" / "response.schema.json"
        kinds = json.loads(schema.read_text())["$defs"]["document"]["properties"]["kind"]["enum"]
        self.assertEqual(emb.KINDS | {""}, set(kinds))

    def test_listing_rules(self):
        town = Meeting(title="Town", detail="/town")
        self.assertNotIn("problems", encode_listing(Listing([town])))
        self.assertEqual(encode_listing(Listing([town], problems=[Problem(2, "Missing date")]))["problems"],
                         [dict(row=2, detail="Missing date")])
        for invalid, message in (
                (Listing([town], problems=[Problem(0, "Missing date")]), "count from 1"),
                (Listing([], problems=[Problem(1, "Missing date")]), "No row could be parsed; row 1: Missing date"),
                (Listing([], has_next=True), "Empty listing with a next page"),
                (Listing([town, Meeting(title="Town")]), "meeting 2: Listing needs a title")):
            with self.assertRaisesRegex(StructureError, message):
                encode_listing(invalid)
        encode_listing(Listing([], has_next=True, skipped=1))

    def test_start_precision(self):
        self.assertEqual(encode_start(""), ("", ""))
        self.assertEqual(encode_start("2026-01-03T15:00")[1], "2026-01-03T15:00:00")
        self.assertEqual(encode_start("2026-01-03")[1], "2026-01-03")
        self.assertEqual(encode_start(local_time("1/3/2026", "%m/%d/%Y"))[1], "2026-01-03")
        self.assertEqual(encode_start(local_time("1/3/2026 00:00", "%m/%d/%Y %H:%M"))[1],
                         "2026-01-03T00:00:00")
        for bad in ("2026-02-30", "1/2/2026", "2026-01-03T06:00Z", "unknown"):
            with self.assertRaises(StructureError):
                encode_start(bad)

    def test_pdf_links(self):
        html = '<a href="/a%20b.PDF?q=1" type="application/pdf; x">Report</a>'
        page = BeautifulSoup(f"<section>{html}{html}<a href='/a'>Other</a></section>", "html.parser")
        link, = pdf_links(page, "section")
        doc = Document.from_link(link, key="a", item="12A", kind="staff_report")
        self.assertEqual(filename(doc.href), "a b.PDF")
        self.assertEqual((doc.label, doc.content_type, doc.item), ("Report", "application/pdf", "12A"))
        with self.assertRaises(StructureError):
            list(pdf_links(page, "article"))


class RunnerTest(unittest.TestCase):
    def setUp(self):
        self.dir = tempfile.TemporaryDirectory()
        self.addCleanup(self.dir.cleanup)
        self.script = Path(self.dir.name, "parser.py")
        self.script.write_text(PARSER)
        self.page = Path(self.dir.name, "page.json")
        self.page.write_text('["a"]')

    def request(self, **fields):
        return dict(version=1, parser="listing", url="https://example.invalid/list",
                    file=str(self.page), format="json", **fields)

    def test_row_facts_require_walker_support(self):
        for facts in ('detail="/town", location="Hall"', 'detail="/town", cancelled=True',
                      'key="m", documents=[], no_meeting_page=True'):
            with self.subTest(facts):
                self.script.write_text("from emb import Listing, Meeting\n"
                                       f"def listing(page): return Listing([Meeting(title='Town', {facts})])")
                self.assertIn("row_facts", parse(self.request(), self.script)["structure_error"])
                self.assertIn("listing", parse(self.request(row_facts=True), self.script))

    def test_params_reach_the_parser(self):
        params = {"tenant": "test-city", "prefix": "Town ", "categories": [2, 12]}
        result = parse(self.request(params=params), self.script)
        self.assertEqual(result["listing"]["meetings"][0]["title"], "Town a")
        self.assertEqual(result["listing"]["meetings"][0]["detail"], "/test-city/a")
        result = parse(self.request(params=params, listing_parser="council"), self.script)
        self.assertEqual(result["listing"]["skipped"], 2)
        self.assertEqual(result["version"], 1)

    def test_response(self):
        self.assertEqual(respond("attachments", lambda: []), {"version": 1, "attachments": []})

        def missing():
            raise StructureError("Missing table.meetings")
        self.assertEqual(respond("listing", missing),
                         {"version": 1, "structure_error": "Missing table.meetings"})

        def blank():
            raise StructureError("")
        self.assertEqual(respond("detail", blank), {"version": 1, "structure_error": "structure error"})
        self.page.write_text("not json")
        self.assertIn("Expected JSON", parse(self.request(params={}), self.script)["structure_error"])

    def test_each_request_sees_its_own_params(self):
        parse(self.request(params={"tenant": "first", "prefix": "Old "}), self.script)
        result = parse(self.request(params={"tenant": "second"}), self.script)
        self.assertEqual(result["listing"]["meetings"][0]["title"], "a")
        self.assertEqual(result["listing"]["meetings"][0]["detail"], "/second/a")
        self.assertEqual(load(self.script)["PREFIX"], "")
        with self.assertRaises(ValueError):
            parse(self.request(params=["tenant"]), self.script)

    def test_command_line(self):
        runner = Path(__file__).with_name("runner.py")
        request = json.dumps(self.request(params={"tenant": "cli"}))
        done = subprocess.run([sys.executable, str(runner), str(self.script)], input=request,
                              capture_output=True, text=True, check=True)
        self.assertEqual(json.loads(done.stdout)["listing"]["meetings"][0]["detail"], "/cli/a")
        for arguments in ([], [str(self.script), "civicclerk", "test-city"]):
            done = subprocess.run([sys.executable, str(runner), *arguments], input=request,
                                  capture_output=True, text=True)
            self.assertNotEqual(done.returncode, 0)
            self.assertEqual(done.stdout, "")
