"""Run from the repository root with sdk/python on PYTHONPATH (`make test`)."""

import unittest
from datetime import date, datetime
from pathlib import Path

from bs4 import BeautifulSoup

from emb import Start
from runner import load

FIXTURES = Path(__file__).parents[2] / "sources" / "sfmta" / "fixtures"


def page(name):
    return BeautifulSoup((FIXTURES / name).read_text(encoding="utf-8"), "html.parser")


class SFMTAStartTest(unittest.TestCase):
    def setUp(self):
        self.parser = load(Path(__file__).with_name("parser.py"))

    def test_afternoon_start(self):
        start = self.parser["detail"](page("calendar_board_regular.html")).start
        self.assertEqual(start, Start(datetime(2026, 5, 19, 13, 0), "Tuesday, May 19, 2026 - 1:00pm"))

    def test_morning_start(self):
        start = self.parser["detail"](page("calendar_cancelled.html")).start
        self.assertEqual(start, Start(datetime(2025, 12, 4, 9, 0), "Thursday, December 4, 2025 - 9:00am"))

    def test_unmatched_text_gives_no_start(self):
        start = self.parser["detail"](page("calendar_time_unparseable.html")).start
        self.assertEqual(start, Start(None, "To be determined"))

    def test_printed_forms(self):
        # Each expected value is what host/meetingparse DateTime, which read
        # these labels before this parser did, returns for the same text.
        day, one_pm = date(2026, 5, 19), datetime(2026, 5, 19, 13, 0)
        for label, want in [
            ("Tuesday, May 19, 2026 - 1:00pm", one_pm),
            ("Thursday, December 4, 2025 - 9:00am", datetime(2025, 12, 4, 9, 0)),
            ("Tuesday, May 19, 2026 - 1:00 pm", one_pm),
            ("Tuesday, May 19, 2026 - 1pm", one_pm),
            ("Tuesday, May 19, 2026 - 1:00 p.m.", one_pm),
            ("Tuesday, May 19, 2026 - 9:30 AM", datetime(2026, 5, 19, 9, 30)),
            ("Tuesday, May 19, 2026 - Noon", datetime(2026, 5, 19, 12, 0)),
            ("Tuesday, May 19, 2026 - 12 noon", datetime(2026, 5, 19, 12, 0)),
            ("Tuesday, May 19, 2026 - Midnight", datetime(2026, 5, 19, 0, 0)),
            ("Tuesday, May 19, 2026 - 12:00am", datetime(2026, 5, 19, 0, 0)),
            ("Tuesday, May 19, 2026 \u2013 1:00pm", one_pm),
            ("Tuesday, May 19, 2026 \u2014 1:00pm", one_pm),
            ("Tuesday, May 19, 2026 - 1:00pm to 4:00pm", one_pm),
            ("Tue, May 19, 2026 - 1:00pm", one_pm),
            ("May 19, 2026 - 1:00pm", one_pm),
            ("Tuesday, May 19, 2026 at 1:00pm", one_pm),
            ("Tuesday,  May 19,  2026  -  1:00pm", one_pm),
            ("Tuesday, May 19, 2026\u00a0-\u00a01:00pm", one_pm),
            # A date with no clock that reads still confirms the day.
            ("Tuesday, May 19, 2026", day),
            ("Tuesday, May 19, 2026 (All day)", day),
            ("Tuesday, May 19, 2026 - 13:00", day),
            ("Tuesday, May 19, 2026 - 13:00pm", day),
            ("Tuesday, May 19, 2026 - 1:75pm", day),
            # The first clock-like text does not read, so a later clock, the
            # end, is not taken for the start.
            ("Tuesday, May 19, 2026 - 9:00amPDT to 5:00pm", day),
            ("May 19, 2026 - 1:00 PM", one_pm),
            ("Tuesday, May 19, 2026 - 12:00pm", datetime(2026, 5, 19, 12, 0)),
            ("Tuesday, May 19, 2026 - 12:30pm", datetime(2026, 5, 19, 12, 30)),
            # Only a clock after the date counts.
            ("1:00pm, Tuesday, May 19, 2026", day),
            ("Posted 9:00am: Tuesday, May 19, 2026 - 1:00pm", one_pm),
            ("To be determined", None),
        ]:
            with self.subTest(label=label):
                got = self.parser["start"](label)
                self.assertEqual(got, Start(want, label))
                # A day alone is a date, never a midnight.
                self.assertIs(type(got.local), type(want))

    def test_where_it_departs_from_the_host_parser(self):
        # DateTime reads each of these differently: as noon, as a clock in
        # "amendment", as 12:30 and as March 2.
        day = date(2026, 5, 19)
        for label, want in [
            ("Tuesday, May 19, 2026 - afternoon", day),
            ("Tuesday, May 19, 2026 - 1:00pm to noon", datetime(2026, 5, 19, 13, 0)),
            ("Tuesday, May 19, 2026 - 1 amendment", day),
            ("Tuesday, May 19, 2026 - 0:30pm", day),
            ("February 30, 2026 - 1:00pm", None),
        ]:
            with self.subTest(label=label):
                self.assertEqual(self.parser["start"](label), Start(want, label))


if __name__ == "__main__":
    unittest.main()
