"""Run the shared vectors of sdk/testdata through the Python encode path.

Each vector is a value a parser returns and the response every SDK must write
for it. See sdk/testdata/README.md.
"""

import json
import unittest
from datetime import date, datetime
from pathlib import Path

from emb import Document, Listing, Meeting, Problem, Start
from runner import respond

VECTORS = Path(__file__).resolve().parent.parent / "testdata"


def start(value):
    if isinstance(value, str):
        return value  # given unparsed, to reach the SDK's own check
    local = value.pop("local", None)
    label = value.pop("label", "")
    if value:
        raise ValueError(f"unknown start fields {sorted(value)}")
    if local is None:
        return Start(None, label)
    return Start(datetime.fromisoformat(local) if "T" in local else date.fromisoformat(local), label)


def meeting(fields):
    # Meeting and Document reject a field they do not have, so a vector with
    # a misspelt field fails here.
    fields = dict(fields)
    if "start" in fields:
        fields["start"] = start(fields["start"])
    if "documents" in fields:
        fields["documents"] = [Document(**doc) for doc in fields["documents"]]
    return Meeting(**fields)


def returned(role, value):
    """Build what the vector says a parser for `role` returned."""
    if role == "attachments":
        return [Document(**doc) for doc in value]
    if role == "detail":
        return meeting(value)
    if role == "listing":
        fields = dict(value)
        fields["meetings"] = [meeting(row) for row in fields["meetings"]]
        fields["problems"] = [Problem(**problem) for problem in fields.get("problems", [])]
        return Listing(**fields)
    raise ValueError(f"unknown role {role!r}")


class SharedVectorsTest(unittest.TestCase):
    def test_vectors(self):
        paths = sorted(VECTORS.glob("*.json"))
        self.assertTrue(paths, f"no vectors in {VECTORS}")
        for path in paths:
            with self.subTest(path.stem):
                vector = json.loads(path.read_text(encoding="utf-8"))
                self.assertEqual(vector.pop("name"), path.stem)
                role, value = vector.pop("role"), vector.pop("input")
                self.assertEqual(len(vector), 1, "a vector has exactly one of want and want_error")
                result = returned(role, value)
                # Through JSON, as the host reads it: a tuple or a date would
                # not survive.
                got = json.loads(json.dumps(respond(role, lambda: result)))
                if "want_error" in vector:
                    self.assertEqual(set(got), {"version", "structure_error"}, got)
                    self.assertIn(vector["want_error"], got["structure_error"])
                else:
                    self.assertEqual(got, vector["want"])


if __name__ == "__main__":
    unittest.main()
