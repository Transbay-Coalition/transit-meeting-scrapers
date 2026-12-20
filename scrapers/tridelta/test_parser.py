"""Offline checks for individual rows in the Board Packets tab."""

import unittest
from pathlib import Path

from bs4 import BeautifulSoup

from emb import StructureError
from runner import load


def row(label, filename):
    return f'<li><a href="/wp-content/uploads/2026/09/{filename}">{label}</a></li>'


AGENDA = row("December_9_2026_Board_Agenda", "December_9_2026_Board_Agenda.pdf")
PACKET = row("December 9, 2026 – Board Packet", "December_9_2026_Board_PACKET.pdf")
APRIL = row("April 22 2026 Board Agenda", "April_22_2026_Board_Agenda-1.pdf")


class BoardPacketsTest(unittest.TestCase):
    def setUp(self):
        self.parse = load(Path(__file__).with_name("parser.py"))["listing"]

    def listing(self, rows):
        html = f'<div class="agenda_content"><div class="rp_content"><ul>{rows}</ul></div></div>'
        return self.parse(BeautifulSoup(html, "html.parser"))

    def test_replaced_file_keeps_identity(self):
        first = self.listing(AGENDA).meetings[0]
        revised = self.listing(AGENDA.replace(".pdf", "-2.pdf")).meetings[0]
        self.assertEqual(first.key, revised.key)
        self.assertEqual(first.documents[0].key, revised.documents[0].key)
        self.assertNotEqual(first.documents[0].href, revised.documents[0].href)

    def test_nonadjacent_files_share_a_meeting_key(self):
        result = self.listing(PACKET + APRIL + AGENDA)
        self.assertEqual(result.problems, [])
        packet, april, agenda = result.meetings
        self.assertEqual(packet.key, "board-2026-12-09")
        self.assertEqual(packet.key, agenda.key)
        self.assertEqual(packet.documents[0].key, "packet")
        self.assertEqual(agenda.documents[0].key, "agenda")
        self.assertEqual(april.key, "board-2026-04-22")

    def test_bad_row_does_not_cost_the_other_meetings(self):
        for bad in [
            "<li>missing link</li>",
            AGENDA.replace("</li>", '<a href="other.pdf">More</a></li>'),
            AGENDA.replace("/wp-content/", "https://[broken/"),
            row("Board Packet", "packet.pdf"),
            row("February 30, 2026 Board Agenda", "agenda.pdf"),
            row("February 28, 2024 – Board Packet", "2024_03_27_Board_Packet-1.pdf"),
            row("March 25, 2026 Board Agenda", "April_22_2026_Board_Agenda.pdf"),
            row("March 25, 2026 Board Agenda", "index.html"),
        ]:
            with self.subTest(bad=bad):
                result = self.listing(AGENDA + bad + APRIL)
                self.assertEqual([p.row for p in result.problems], [2])
                self.assertEqual(len(result.meetings), 2)

    def test_missing_or_unreadable_archive_fails(self):
        with self.assertRaises(StructureError):
            self.parse(BeautifulSoup(f"<ul>{AGENDA}</ul>", "html.parser"))
        for rows in ["", "<li>changed layout</li>"]:
            with self.assertRaises(StructureError):
                self.listing(rows)
