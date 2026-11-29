#!/usr/bin/env python3
"""Prepare index-scoped runtime keys on the deployment's Meilisearch instance."""
import argparse
import json
import os
from pathlib import Path
import re
import tempfile
from urllib.error import HTTPError
from urllib.parse import urlsplit
from urllib.request import HTTPRedirectHandler, Request, build_opener

OWNERS = {
    "catalog": ("CATALOG_SEARCH_INDEX", "catalog_entries", "c24355b5-cf3f-494a-9168-a8e074653c17"),
    "asset": ("ASSET_SEARCH_INDEX", "asset_published", "5d40d3fa-a58e-4cd2-acff-c6a832b378fc"),
}
ACTIONS = {"search", "indexes.get", "indexes.create", "settings.update", "tasks.get",
           "documents.add", "documents.delete"}


class NoRedirect(HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


def prepare(endpoint, master, owner, index, uid):
    # The public UID identifies this owner; the server derives its secret from the master key.
    opener = build_opener(NoRedirect())

    def request(method, path, body=None):
        data = None if body is None else json.dumps(body).encode()
        req = Request(endpoint + path, data=data, method=method, headers={
            "Content-Type": "application/json", "Authorization": "Bearer " + master,
        })
        with opener.open(req, timeout=10) as response:
            return json.load(response)

    try:
        key = request("GET", "/keys/" + uid)
    except HTTPError as error:
        if error.code != 404 or json.load(error).get("code") != "api_key_not_found":
            raise
        key = request("POST", "/keys", {"uid": uid, "name": f"ADDP {owner}",
                      "actions": sorted(ACTIONS), "indexes": [index], "expiresAt": None})
    if (key["uid"] != uid or set(key["actions"]) != ACTIONS or key["indexes"] != [index]
            or key["expiresAt"] is not None or not re.fullmatch(r"[a-fA-F0-9]{64}", key["key"])):
        raise ValueError(f"{owner} Meilisearch runtime key has unexpected scope or format")
    return key["key"]


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--output", required=True, type=Path)
    args = parser.parse_args()
    endpoint = os.environ["MEILISEARCH_URL_LOCAL"].rstrip("/")
    url = urlsplit(endpoint)
    if url.scheme not in {"http", "https"} or not url.hostname or url.username or url.password or url.query or url.fragment:
        parser.error("invalid Meilisearch deployment endpoint")
    master = os.environ["MEILISEARCH_MASTER_KEY"]
    if not master:
        parser.error("Meilisearch deployment secret is required")
    lines = []
    indices = {os.environ.get("MANAGER_SEARCH_CONTENT_INDEX") or "manager_content_documents"}
    configured = []
    for owner, (var, default, uid) in OWNERS.items():
        index = os.environ.get(var) or default
        if not re.fullmatch(r"[a-zA-Z0-9_-]+", index):
            parser.error(f"invalid {owner} Meilisearch index")
        if index in indices:
            parser.error("search owners must use distinct physical indices")
        indices.add(index)
        configured.append((owner, index, uid))
    for owner, index, uid in configured:
        key = prepare(endpoint, master, owner, index, uid)
        var = f"ADDP_MEILISEARCH_{owner.upper()}_KEY"
        lines.append(f"export {var}={key}\n")
    args.output.parent.mkdir(mode=0o700, parents=True, exist_ok=True)
    with tempfile.NamedTemporaryFile("w", dir=args.output.parent, delete=False) as out:
        try:
            out.writelines(lines)
            out.flush()
            os.replace(out.name, args.output)
        finally:
            Path(out.name).unlink(missing_ok=True)


if __name__ == "__main__":
    main()
