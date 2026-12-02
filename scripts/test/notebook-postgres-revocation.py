"""Verify PostgreSQL Grant withdrawal through a single live Notebook kernel."""
from contextlib import closing
from importlib import import_module

notebook = import_module("scripts.test.develop-notebook-storage-online")


def verify_revocation(client, session, engine_id, schema, table, grant_id, revoke):
    before_code = f"""
import json, os
from addp_common.notebook import engines
held_table = engines.client({engine_id!r}).table(schema={schema!r}, name={table!r})
print(json.dumps({{"pid": os.getpid(), "object": id(held_table), "rows": len(held_table.head(1))}}))
"""
    after_code = """
try:
    held_table.head(1)
except engines.NotebookDataForbiddenError as exc:
    denied = str(exc).endswith("HTTP 403 (notebook_data_forbidden)")
else:
    denied = False
print(json.dumps({"pid": os.getpid(), "object": id(held_table), "denied": denied}))
"""
    with closing(notebook.open_kernel(client, session)) as connection:
        before = notebook.execute_kernel_json(connection, before_code)
        notebook.require(before["rows"] == 1, "granted table did not return its fixture row")
        receipt = revoke(grant_id)
        notebook.require(receipt.get("request_id") == grant_id and receipt.get("revoked_request_ids") == [grant_id]
                         and receipt.get("revoked_at"), "System did not confirm withdrawal of only the fixture Grant")
        after = notebook.execute_kernel_json(connection, after_code)
    notebook.require((before["pid"], before["object"]) == (after["pid"], after["object"]),
                     "kernel or cached table object changed after withdrawal")
    notebook.require(after["denied"] is True, "cached table did not receive notebook_data_forbidden (403)")
    return {"grant_id": grant_id, "session_id": session["id"], "kernel_pid": before["pid"], "same_table_object": True,
            "rows_before_revocation": before["rows"], "after_revocation": "403 notebook_data_forbidden"}
