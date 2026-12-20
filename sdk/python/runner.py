"""Run one parser call: python runner.py PARSER.py < request.json

Translates what the parser returned into the response of docs/contract.md.
"""

import json
import runpy
import sys
from contextlib import redirect_stdout
from pathlib import Path

from bs4 import BeautifulSoup

import emb
from emb import (StructureError, encode, encode_documents, encode_listing,  # noqa: F401
                 encode_start)


def structure_error(error):
    return {"version": 1, "structure_error": str(error).strip() or "structure error"}


def respond(name, produce, *, row_facts=True):
    """Return the whole response for the value produce() returns as parser `name`."""
    try:
        result = produce()
        if name == "attachments":
            body = encode_documents(result)
        elif name == "listing":
            body = encode_listing(result)
            if not row_facts and any(
                "location" in row or "cancelled" in row or "no_meeting_page" in row
                for row in body["meetings"]
            ):
                raise StructureError("This listing requires a walker with row_facts support")
        else:
            body = encode(result, listing=False)
    except StructureError as error:
        return structure_error(error)
    return {"version": 1, name: body}


def load(script, params=None):
    """Run a parser script as the host does and return its module globals."""
    emb.params = dict(params or {})
    return runpy.run_path(str(script))


def parse(request, script):
    name = request["parser"]
    if request["version"] != 1 or name not in ("listing", "detail", "attachments"):
        raise ValueError("Unsupported parser request")
    params = request.get("params", {})
    if not isinstance(params, dict):
        raise ValueError("Expected params to be an object")
    body = Path(request["file"]).read_text(encoding="utf-8-sig")
    parser = load(script, params)[request.get("listing_parser") or name]
    if request.get("format") == "json":
        try:
            page = json.loads(body)
        except json.JSONDecodeError as error:
            return structure_error(f"Expected JSON: {error}")
    else:
        page = BeautifulSoup(body, "html.parser")
    return respond(name, lambda: parser(page), row_facts=request.get("row_facts") is True)


if __name__ == "__main__":
    if len(sys.argv) == 3 and sys.argv[2] == "--directed":
        import directed
        directed.serve(lambda: runpy.run_path(sys.argv[1])["run"])
        sys.exit(0)
    if len(sys.argv) != 2:
        sys.exit("usage: runner.py PARSER.py < request.json")
    with redirect_stdout(sys.stderr):
        result = parse(json.load(sys.stdin), sys.argv[1])
    json.dump(result, sys.stdout)
