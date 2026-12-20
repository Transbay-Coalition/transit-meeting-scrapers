"""Whole-run SDK. The client asks the host to perform every fetch."""
import base64
import json
import sys
from contextlib import redirect_stdout


_REQUEST_LIMIT = 64 << 10
_RESULT_LIMIT = 1 << 20
_INPUT_LIMIT = 24 << 20


class FetchError(Exception):
    """The host reported a recoverable fetch failure."""

    def __init__(self, response):
        super().__init__(response["error"])
        self.response = response


def _read(stream):
    line = stream.readline(_INPUT_LIMIT + 1)
    if len(line) > _INPUT_LIMIT or not line.endswith(b"\n"):
        raise ValueError("Invalid directed input frame")
    frame = json.loads(line)
    if not isinstance(frame, dict) or len(frame) != 1:
        raise ValueError("Expected one directed message")
    return frame


def _write(stream, frame, limit):
    line = json.dumps(frame, allow_nan=False).encode() + b"\n"
    if len(line) > limit:
        raise ValueError("Directed frame exceeds its size limit")
    stream.write(line)
    stream.flush()


class Client:
    def __init__(self, stdin, stdout):
        self._stdin = stdin
        self._stdout = stdout
        self._id = 0

    def get(self, url):
        return self._request("GET", url)

    def post_form(self, url, form):
        """Send a mapping from field names to lists of strings."""
        return self._request("POST", url, form=form)

    def capture(self, url):
        return self._request("GET", url, capture=True)

    def _request(self, method, url, **fields):
        self._id += 1
        request = dict(id=self._id, method=method, url=url, **fields)
        _write(self._stdout, {"request": request}, _REQUEST_LIMIT)
        response = _read(self._stdin).get("response")
        if not isinstance(response, dict) or response.get("id") != self._id:
            raise ValueError("Expected response to the current directed request")
        if response.get("error"):
            raise FetchError(response)
        response["body"] = base64.b64decode(response.get("body", ""), validate=True)
        return response


def serve(load, *, stdin=None, stdout=None):
    """Run the callable supplied by load when the host starts one invocation."""
    stdin = sys.stdin.buffer if stdin is None else stdin
    stdout = sys.stdout.buffer if stdout is None else stdout
    start = _read(stdin).get("start")
    if not isinstance(start, dict) or start.get("version") != 1:
        raise ValueError("Expected supported directed start")
    with redirect_stdout(sys.stderr):
        result = load()(Client(stdin, stdout), start)
    _write(stdout, {"result": result}, _RESULT_LIMIT)
