"""Read DM8 SQL-log windows from a disposable, exclusively used reader."""
from dataclasses import dataclass
import re
import subprocess
import time


MODE = 'SELECT SF_GET_CASE_SENSITIVE_FLAG()'
END = 'SELECT 1 AS ADDP_AUDIT_END'
HEALTH = 'SELECT BUILD_VERSION FROM V$INSTANCE'
CATALOG = ("SELECT o.OBJECT_ID FROM SYS.ALL_OBJECTS o JOIN SYS.VSYSOBJTABLES b ON b.ID = o.OBJECT_ID "
           "WHERE o.OWNER = ? AND o.OBJECT_NAME = ? AND o.OBJECT_TYPE='TABLE' "
           "AND b.SUBTYPE$='UTAB' AND b.VALID='Y' AND BITAND(b.INFO3, ?)=0 "
           "AND NOT EXISTS (SELECT 1 FROM SYS.ALL_TAB_COLS c "
           "WHERE c.OWNER=o.OWNER AND c.TABLE_NAME=o.OBJECT_NAME AND c.VIRTUAL_COLUMN='YES')")
HEADER = re.compile(
    r'^\d{4}-\d\d-\d\d \d\d:\d\d:\d\d\.\d+ \(EP\[(?P<instance>\d+)\] '
    r'sess:(?P<session>0x[0-9a-fA-F]+) thrd:\d+ user:(?P<user>\S*) trxid:(?P<transaction>\d+) '
    r'stmt:(?P<statement>0x[0-9a-fA-F]+|0) appname:(?P<app>.*?)(?: ip:\S+)?\) '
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


class NativeLog:
    """Audit one dedicated reader on the caller's disposable DM8 container."""

    def __init__(self, execute, admin, reader_query, open_closer, reader):
        if not re.fullmatch(r'ADDP_READ_[A-Z0-9]+', reader):
            raise ValueError('expected the isolated DM8 reader')
        self.execute = execute
        self.admin = admin
        self.reader_query = reader_query
        self.open_closer = open_closer
        self.reader = reader
        self.closer = None

    def configure(self):
        self.execute(
            ['sh', '-ec', 'mkdir -m 700 /tmp/addp-source-audit; cat > /opt/dmdata/DAMENG/sqllog.ini'],
            f'''[SLOG_ALL]
FILE_PATH = /tmp/addp-source-audit
PART_STOR = 0
SWITCH_MODE = 0
ASYNC_FLUSH = 0
ITEMS = 0
SQL_TRACE_MASK = 2:3:23:24:25:27
MIN_EXEC_TIME = 0
USER_MODE = 1
USERS = {self.reader}
''',
        )
        self.admin("CALL SP_SET_PARA_VALUE(1,'SVR_LOG',1);\nCALL SP_REFRESH_SVR_LOG_CONFIG();")
        self.closer = self.open_closer()
        self.close(END)

    def snapshot(self):
        result = self.execute(['sh', '-ec', '''
set -- /tmp/addp-source-audit/dmsql_*.log
if [ "$#" -eq 1 ] && [ ! -e "$1" ]; then exit 0; fi
test "$#" -eq 1 && test -f "$1"
stat -c '%d:%i:%n' "$1"
cat "$1"
'''])
        generation, _, text = result.partition('\n')
        return Snapshot(generation, text)

    def close(self, query):
        if query != END:
            raise ValueError('invalid closing observation')
        previous = self.snapshot()
        if self.closer is None or self.closer.poll() is not None:
            raise ValueError('DM8 closing connection is not available')
        self.closer.stdin.write(query + ';\nROLLBACK;\n')
        self.closer.stdin.flush()
        deadline = time.monotonic() + 5
        while True:
            current = self.snapshot()
            if previous.generation and (previous.generation != current.generation or not current.text.startswith(previous.text)):
                raise ValueError('DM8 audit stream changed before the closing observation')
            for line in current.text[len(previous.text):].splitlines():
                match = HEADER.fullmatch(line)
                if match and match['user'] == self.reader and match['kind'] == 'SEL':
                    completion = COMPLETION.search(match['sql'])
                    if completion and match['sql'][:completion.start()].rstrip(';') == END:
                        return current
            if time.monotonic() >= deadline:
                raise ValueError('DM8 closing observation did not reach the native log')
            time.sleep(0.1)

    def stop(self):
        if self.closer is not None:
            try:
                if self.closer.poll() is None:
                    self.closer.stdin.write('EXIT\n')
                    self.closer.stdin.flush()
                self.closer.communicate(timeout=10)
            except (BrokenPipeError, subprocess.TimeoutExpired):
                self.closer.kill()
                self.closer.communicate()


def disposable_log(container, admin_password, reader, reader_password, *, environment=None):
    def execute(arguments, data=None):
        process = subprocess.run(['docker', 'exec', '-i', container, *arguments], input=data,
                                 text=True, capture_output=True, timeout=30, env=environment)
        if process.returncode:
            raise ValueError('isolated DM8 command failed')
        return process.stdout

    def sql(account, password, statements):
        result = execute(['/opt/dmdbms/bin/disql', '/nolog'],
                         f'CONNECT {account}/"{password}"@127.0.0.1:5236\n{statements}\nEXIT\n')
        if re.search(r'\[-[0-9]+\]', result) or 'Server[127.0.0.1:5236]' not in result:
            raise ValueError('isolated DM8 statement failed')
        return result

    def query(statement):
        return sql(reader, reader_password, 'SET AUTOCOMMIT OFF\nSET TRANSACTION READ ONLY;\n' + statement + ';\nROLLBACK;')

    def open_closer():
        process = subprocess.Popen(['docker', 'exec', '-i', container, '/opt/dmdbms/bin/disql', '/nolog'],
                                   text=True, stdin=subprocess.PIPE, stdout=subprocess.DEVNULL,
                                   stderr=subprocess.DEVNULL, env=environment)
        process.stdin.write(f'CONNECT {reader}/"{reader_password}"@127.0.0.1:5236\nSET AUTOCOMMIT OFF\n')
        process.stdin.flush()
        return process

    return NativeLog(execute, lambda statements: sql('SYSDBA', admin_password, statements), query, open_closer, reader)


def disposable_probe(container, admin_password, reader, reader_password):
    log = disposable_log(container, admin_password, reader, reader_password)
    try:
        log.configure()
        start = log.snapshot()
        log.reader_query('SELECT ITEM_CODE FROM ADDP_BUSINESS.ADDP_RELATIONAL_SAMPLE WHERE ID=1')
        return verify_window(start, log.close(END), reader, 1)
    finally:
        log.stop()


def diagnostic_shape(before, after, reader):
    if before.generation != after.generation or not after.text.startswith(before.text):
        return []
    controls = ((END, 'end'), ('SELECT USER', 'session_user'), (MODE, 'mode'), (HEALTH, 'engine_health'),
                ('SELECT O.OBJECT_ID', 'catalog'), ('LOCK TABLE ', 'table_lock'),
                ('SET TRANSACTION', 'transaction'), ('COMMIT', 'transaction'),
                ('ROLLBACK', 'transaction'), ('SELECT ', 'select'))
    result = []
    for line in after.text[len(before.text):].splitlines():
        match = HEADER.fullmatch(line)
        if not match:
            result.append({'record': 'continuation' if line[:1].isspace() else 'unparsed'})
        elif match['user'] == reader:
            sql = match['sql'].upper()
            result.append({'record': match['kind'], 'session': match['session'], 'transaction': match['transaction'],
                           'statement': match['statement'], 'completed': bool(COMPLETION.search(match['sql'])),
                           'control': next((name for prefix, name in controls if sql.startswith(prefix)), 'other')})
    return result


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
            if not records or not line[0].isspace():
                raise ValueError('unrecognized DM8 audit record')
            records[-1][1].append(line)

    arrivals, completions = {}, {}
    mode, catalog, locks, barriers, health = [], [], [], [], []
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
        sql = sql.rstrip(';')
        if len(lines) > 1 and sql.upper() != CATALOG.upper():
            raise ValueError('unrecognized multiline DM8 statement')
        transaction = tuple(header[key] for key in ('instance', 'session', 'transaction'))
        statement = (*transaction[:2], header['statement'], sql)
        if end:
            identity = ':'.join((*transaction, end['id']))
            if identity in native_ids:
                raise ValueError('duplicate DM8 native completion identity')
            native_ids.add(identity)
        if sql.upper() in TRANSACTION:
            continue
        # DISQL issues this one identity query while opening the calibration
        # or closing connection. Product connections get no such exclusion.
        if not barriers and header['app'] == 'disql' and sql.upper() == 'SELECT USER':
            continue
        # The pinned provider's periodic connection check uses its own
        # connection and queries only the DM8 build, outside a transaction.
        if sql.upper() == HEALTH and transaction[2] == '0' and header['kind'] in ('ORA', 'SEL'):
            if end:
                if header['kind'] != 'SEL' or end['rows'] != '1':
                    raise ValueError('invalid DM8 engine health completion')
                health.append(identity)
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
        if transaction[2] != '0':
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
                arrivals[statement] = transaction[2]
            elif header['kind'] != 'SEL' or statement not in arrivals or statement in completions:
                raise ValueError('DM8 business SELECT event has no matching arrival')
            elif arrivals[statement] not in ('0', transaction[2]):
                raise ValueError('DM8 business SELECT changed transaction after arrival')
            elif end:
                if transaction[2] == '0':
                    raise ValueError('DM8 business SELECT completion has no transaction')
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
                native_health_ids=health,
                closing_observation=barriers[0][1],
                audit_start_bytes=len(before.text.encode()), audit_end_bytes=len(after.text.encode()))
