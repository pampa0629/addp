"""Read DM8 SQL-log windows from a disposable, exclusively used reader."""
from dataclasses import dataclass
import re


MODE = 'SELECT SF_GET_CASE_SENSITIVE_FLAG()'
END = 'SELECT 1 AS ADDP_AUDIT_END'
CATALOG = ("SELECT o.OBJECT_ID FROM SYS.ALL_OBJECTS o JOIN SYS.VSYSOBJTABLES b ON b.ID = o.OBJECT_ID "
           "WHERE o.OWNER = ? AND o.OBJECT_NAME = ? AND o.OBJECT_TYPE='TABLE' "
           "AND b.SUBTYPE$='UTAB' AND b.VALID='Y' AND BITAND(b.INFO3, ?)=0 "
           "AND NOT EXISTS (SELECT 1 FROM SYS.ALL_TAB_COLS c "
           "WHERE c.OWNER=o.OWNER AND c.TABLE_NAME=o.OBJECT_NAME AND c.VIRTUAL_COLUMN='YES')")
HEADER = re.compile(
    r'^\d{4}-\d\d-\d\d \d\d:\d\d:\d\d\.\d+ \(EP\[(?P<instance>\d+)\] '
    r'sess:(?P<session>0x[0-9a-fA-F]+) thrd:\d+ user:(?P<user>\S*) trxid:(?P<transaction>\d+) '
    r'stmt:(?P<statement>0x[0-9a-fA-F]+|0) appname:.*?\) '
    r'\[(?P<kind>[A-Z]+)\]:?\s*(?P<sql>.*)$')
COMPLETION = re.compile(
    r'\s+EXECTIME: \d+\(ms\)(?: ROWCOUNT: (?P<rows>\d+)\(rows\))? EXEC_ID: (?P<id>[1-9]\d*)\.?$')
LOCK = re.compile(r'LOCK TABLE "([A-Z][A-Z0-9_]*)"\."([A-Z][A-Z0-9_]*)" IN INTENT SHARE MODE NOWAIT')
TRANSACTION = {'COMMIT', 'ROLLBACK', 'SET TRANSACTION READ ONLY', 'SET TRANSACTION READ WRITE'}


@dataclass(frozen=True)
class Snapshot:
    # The collector supplies the generation of the complete append-only stream.
    generation: str
    text: str


def verify_window(before, after, reader, expected_selects, locked_tables=()):
    if (not before.generation or before.generation != after.generation
            or not after.text.startswith(before.text) or (after.text and not after.text.endswith('\n'))
            or (before.text and not before.text.endswith('\n'))):
        raise ValueError('DM8 audit stream changed or ended in a partial record')
    records = []
    for line in after.text[len(before.text):].splitlines():
        header = HEADER.fullmatch(line)
        if header:
            records.append((header, [header['sql']]))
        elif line.strip():
            # Only indented continuations of the known multiline directory
            # query are part of an owned statement. A broken header is fatal.
            if (not records or not line[0].isspace()
                    or (records[-1][0]['user'] == reader and
                        ' '.join(records[-1][1][0].split()).upper() != 'SELECT O.OBJECT_ID')):
                raise ValueError('unrecognized DM8 audit record')
            records[-1][1].append(line)

    arrivals, completions = set(), {}
    mode, catalog, locks, barriers = [], [], [], []
    native_ids, business_transactions = set(), set()
    for header, lines in records:
        if header['user'] != reader:
            continue
        sql = ' '.join(' '.join(lines).split())
        end = COMPLETION.search(sql)
        if end:
            sql = sql[:end.start()]
        elif 'EXECTIME:' in sql or 'EXEC_ID:' in sql:
            raise ValueError('incomplete DM8 audit completion')
        transaction = tuple(header[key] for key in ('instance', 'session', 'transaction'))
        statement = (*transaction, header['statement'], sql)
        if end:
            identity = ':'.join((*transaction, end['id']))
            if identity in native_ids:
                raise ValueError('duplicate DM8 native completion identity')
            native_ids.add(identity)
        if sql.rstrip(';').upper() in TRANSACTION:
            continue
        if barriers:
            raise ValueError('DM8 reader activity after closing observation')
        lock = LOCK.fullmatch(sql)
        if sql.upper() == END:
            if end:
                if header['kind'] != 'SEL' or end['rows'] != '1':
                    raise ValueError('invalid DM8 closing observation')
                barriers.append((transaction, identity))
            continue
        business_transactions.add(transaction)
        if sql.upper() == MODE:
            if end and header['kind'] == 'SEL' and end['rows'] == '1':
                mode.append(identity)
        elif sql.upper() == CATALOG.upper():
            if end and header['kind'] == 'SEL' and end['rows'] == '1':
                catalog.append(identity)
        elif lock:
            if end and header['kind'] == 'DML':
                locks.append((lock.groups(), identity))
        elif re.match(r'^SELECT\s', sql, re.IGNORECASE):
            if header['kind'] == 'ORA' and not end:
                if statement in arrivals:
                    raise ValueError('duplicate DM8 business SELECT arrival')
                arrivals.add(statement)
            elif header['kind'] != 'SEL' or statement not in arrivals or statement in completions:
                raise ValueError('DM8 business SELECT event has no matching arrival')
            elif end:
                completions[statement] = (identity, end['rows'])
        else:
            raise ValueError('unexpected statement by the isolated DM8 reader')

    if (len(barriers) != 1 or len(business_transactions) != 1
            or barriers[0][0][:2] in {tx[:2] for tx in business_transactions}
            or any(tx[2] == '0' for tx in business_transactions)):
        raise ValueError('DM8 audit does not identify an isolated, closed execution window')
    if (len(mode) != bool(locked_tables) or len(catalog) != 2 * len(locked_tables)
            or sorted(table for table, _ in locks) != sorted(locked_tables)):
        raise ValueError('DM8 guarded table observations do not match the expected scope')
    if (len(arrivals) != expected_selects or len(completions) != expected_selects
            or any(rows != '1' for _, rows in completions.values())):
        raise ValueError(f'DM8 business SELECT count mismatch: expected {expected_selects}, '
                         f'arrived {len(arrivals)}, completed {len(completions)}')
    return dict(source_selects=len(arrivals), completed_selects=len(completions),
                native_select_ids=[identity for identity, _ in completions.values()], native_mode_ids=mode,
                native_catalog_ids=catalog, native_table_locks={'.'.join(table): identity for table, identity in locks},
                closing_observation=barriers[0][1],
                audit_start_bytes=len(before.text.encode()), audit_end_bytes=len(after.text.encode()))
