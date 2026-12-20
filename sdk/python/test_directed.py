import io
import json
import unittest

from directed import FetchError, serve


class DirectedTest(unittest.TestCase):
    def test_exchange(self):
        input_frames = [
            {"start": {"version": 1, "source": "example"}},
            {"response": {"id": 1, "status": 200, "body": "YWJj"}},
            {"response": {"id": 2, "error": "unavailable"}},
            {"response": {"id": 3, "capture": "file-1"}},
        ]
        stdin = io.BytesIO(b"".join(json.dumps(item).encode() + b"\n" for item in input_frames))
        stdout = io.BytesIO()

        def run(client, start):
            self.assertEqual(start["source"], "example")
            self.assertEqual(client.get("/list")["body"], b"abc")
            with self.assertRaisesRegex(FetchError, "unavailable"):
                client.post_form("/search", {"q": ["a", "b"]})
            self.assertEqual(client.capture("/file")["capture"], "file-1")
            return {"complete": False, "seen": ["meeting"]}

        serve(lambda: run, stdin=stdin, stdout=stdout)
        self.assertEqual([json.loads(line) for line in stdout.getvalue().splitlines()], [
            {"request": {"id": 1, "method": "GET", "url": "/list"}},
            {"request": {"id": 2, "method": "POST", "url": "/search", "form": {"q": ["a", "b"]}}},
            {"request": {"id": 3, "method": "GET", "url": "/file", "capture": True}},
            {"result": {"complete": False, "seen": ["meeting"]}},
        ])
