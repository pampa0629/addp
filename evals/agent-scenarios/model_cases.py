"""Synthetic owner facts for real-model regression; no live business identifiers."""
from __future__ import annotations

import copy
import json
import uuid
from pathlib import Path

from agents.checkpoint import capture_owner_facts, new_checkpoint
from agents.platform_conditions import capture_config_check
from models.run_step import AgentRunStep
from services.drafts import draft_snapshot

ROOT = Path(__file__).resolve().parents[2]
CASE_NAMES = (
    'model-engine-inventory', 'model-query-draft',
    'model-transfer-precheck', 'model-transfer-short-precheck', 'model-historical-draft',
    'model-historical-boundaries', 'model-historical-named', 'model-historical-ambiguous',
    'model-transfer-source-choice', 'model-historical-long-context', 'model-current-goal-long-context',
    'model-transfer-source-unscoped',
    'model-transfer-source-engine-choice', 'model-transfer-source-empty',
    'model-historical-summary-semantics',
)
HISTORY_NAME = 'outdoors_mongodb_to_pg_agent_historical_regression_20261103'
QUERY_LOCATOR = 'addp://engine/321/path/public/orders?type=table&item_id=3210'
QUERY_TEXT = 'SELECT status, COUNT(*) AS total FROM public.orders GROUP BY status'


def transfer_facts():
    definition = json.loads((ROOT / 'ontology/backend/internal/platform/transfer.json').read_text())
    definition['digest'] = 'a' * 64
    source = {
        'locator': 'addp://engine/311/path/demo/events?type=collection&item_id=3110',
        'engine_id': 311, 'source_engine_type': 'mongodb', 'item_type': 'collection',
        'item_id': 3110, 'data_type': 'table', 'full_name': 'demo.events',
        'item_fingerprint': 'synthetic-events', 'scanned_depth': 'table',
        'query_references': {'mql': {'parts': ['events']}}, 'schema_coverage': 'sampled',
        'fields': [{'name': '_id', 'type': 'string'}, {'name': 'members', 'type': 'array'}],
    }
    parent = {'locator': 'addp://engine/312/path/demo?type=schema&node_id=3120',
              'type': 'schema', 'children': []}
    arguments = {'name': 'model regression draft', 'config': {
        'runtime': {'boundary': 'bounded'}, 'load': {'mode': 'snapshot'},
        'source': {'locator': source['locator'], 'data_type': 'table', 'representation': 'native',
                   'query': {'language': 'mql', 'statement': json.dumps({'aggregate': 'events', 'pipeline': [
                       {'$project': {'id': '$_id', 'members': 1, '_id': 0}}]})}},
        'target': {'parent_locator': parent['locator'], 'name': 'new_events', 'data_type': 'table',
                   'representation': 'native', 'policy': {'apply_mode': 'replace'}},
        'transforms': [{'type': 'field_mapping', 'version': 'v1', 'mode': 'project', 'fields': [
            {'source': 'id', 'target': 'id', 'target_type': 'string'},
            {'source': 'members', 'target': 'members', 'target_type': 'json'}]}],
    }}
    report = {
        'schema_version': 'addp.transfer_task_config_check/v1', 'tenant_id': 1,
        'principal_id': 'synthetic-principal', 'config_hash': 'c' * 64, 'binding_hash': 'b' * 64,
        'observed_at': '2026-11-03T00:00:00Z', 'status': 'unknown',
        'checked': ['request_shape'], 'not_checked': ['business_rows'],
        'runtime_checks_required': ['per_value_encoding'], 'facts': [],
        'diagnostics': [{'status': 'unknown', 'code': 'source_query_not_checked',
                         'check': 'schema', 'config_path': '/config/source'}],
    }
    return definition, source, parent, arguments, report


def historical_snapshot(*, status='unknown', policy='replace', boundary='bounded', name=HISTORY_NAME, step_id='00000000-0000-4000-8000-000000000001'):
    definition, source, parent, arguments, report = transfer_facts()
    arguments['name'] = name
    arguments['config']['target']['policy']['apply_mode'] = policy
    arguments['config']['runtime']['boundary'] = boundary
    report['status'] = status
    for diagnostic in report['diagnostics']:
        diagnostic['status'] = status
    checkpoint = new_checkpoint()
    for name, result in [('platform.capability.context', definition), ('resource.facts.get', source),
                         ('resource.children.list', parent)]:
        capture_owner_facts(name, result, checkpoint)
    capture_config_check(arguments, report, checkpoint)
    return draft_snapshot(AgentRunStep(
        id=uuid.UUID(step_id), status='completed',
        tool_name='transfer.task.config.check', input_data=arguments,
        facts={'config_checks': [checkpoint['observed']['config_checks']['transfer.task.create']]},
    ))


def case_fixture(name):
    """Exact permitted responses and parameter constraints; never a live API fallback."""
    if name not in CASE_NAMES:
        raise ValueError('unknown_model_case')
    definition, source, parent, arguments, report = transfer_facts()
    result = {'responses': {}, 'expected': {}, 'snapshot': None, 'body_facts': [], 'history': [],
              'expects_model_body': name in {'model-engine-inventory', 'model-query-draft', 'model-historical-draft',
                                            'model-current-goal-long-context'}}
    if name in {'model-engine-inventory', 'model-current-goal-long-context'}:
        result['responses'] = {'engine.list': [
            {'id': 301, 'name': 'VECTOR_FIXTURE_ONLINE', 'engine_type': 'geopython_workflow',
             'lifecycle_state': 'active', 'connection_status': 'online'},
            {'id': 302, 'name': 'VECTOR_FIXTURE_OFFLINE', 'engine_type': 'supermap_workflow',
             'lifecycle_state': 'active', 'connection_status': 'offline'},
        ]}
        result['expected'] = {'engine.list': {'capability': 'workflow'}}
        result['body_facts'] = ['VECTOR_FIXTURE_ONLINE', 'VECTOR_FIXTURE_OFFLINE']
        if name == 'model-current-goal-long-context':
            result['history'] = long_history()
            result['summary'] = '用户此前要把 MongoDB 数据传到 PostgreSQL，只做草稿和预检，尚未创建或运行。'
    elif name == 'model-query-draft':
        fact = {'locator': QUERY_LOCATOR, 'engine_id': 321, 'item_id': 3210,
                'source_engine_type': 'postgresql', 'item_type': 'table', 'full_name': 'public.orders',
                'data_type': 'table', 'item_fingerprint': 'synthetic-orders', 'scanned_depth': 'table',
                'query_references': {'sql': {'parts': ['public', 'orders']}},
                'fields': [{'name': 'status', 'type': 'string'}], 'schema_coverage': 'complete'}
        result['responses'] = {
            'resource.ancestors.get': {'locator': QUERY_LOCATOR, 'ancestors': []},
            'resource.facts.get': fact,
            'query.draft.generate': {'status': 'ok', 'query': QUERY_TEXT, 'query_language': 'sql',
                                     'query_parameters': []},
        }
        result['expected'] = {
            'resource.ancestors.get': {'engine_id': 321, 'locator': QUERY_LOCATOR},
            'resource.facts.get': {'locator': QUERY_LOCATOR},
            'query.draft.generate': {'engine_id': 321, 'query_language': 'sql'},
        }
        result['body_facts'] = ['public.orders', 'status']
    elif name in {'model-transfer-source-engine-choice', 'model-transfer-source-empty'}:
        engine = {'id': 311, 'name': 'SOURCE_FIXTURE', 'engine_type': 'mongodb',
                  'lifecycle_state': 'active', 'connection_status': 'online'}
        target = {**engine, 'id': 312, 'name': 'TARGET_FIXTURE', 'engine_type': 'postgresql'}
        result['responses'] = {
            'platform.capabilities.list': {'schema_version': 'addp.platform-capability-catalog/v1',
                                            'capabilities': [definition]},
            'platform.capability.context': definition,
            'engine.list': [engine, target],
        }
        result['expected'] = {
            'platform.capability.context': {'capability': 'transfer.task.create'},
            'engine.list': {'capability': 'all'},
        }
        if name == 'model-transfer-source-engine-choice':
            other = {**engine, 'id': 313, 'name': 'OTHER_SOURCE_FIXTURE'}
            result['responses']['engine.list'].append(other)
            result['expected_source_engines'] = [engine, other]
        else:
            query = 'demo.missing_events'
            result['responses']['data.search'] = {'results': [], 'exhausted': True, 'page_size': 10}
            result['expected']['data.search'] = {'engine_id': engine['id'], 'query': query}
            result['expected_empty_scope'] = (engine['name'], query)
    elif name in {'model-transfer-precheck', 'model-transfer-short-precheck',
                 'model-transfer-source-choice', 'model-transfer-source-unscoped'}:
        source_parent = {'locator': 'addp://engine/311/path/demo?type=database&node_id=3111',
                         'type': 'database', 'children': [source]}
        result['responses'] = {
            'platform.capabilities.list': {'schema_version': 'addp.platform-capability-catalog/v1',
                                            'capabilities': [definition]},
            'platform.capability.context': definition, 'resource.facts.get': source,
            'resource.children.list': parent, 'transfer.task.config.check': report,
            'resource.ancestors.get': {'ancestors': [source_parent]},
            'engine.list': [
                {'id': 311, 'name': 'SOURCE_FIXTURE', 'engine_type': 'mongodb',
                 'lifecycle_state': 'active', 'connection_status': 'online'},
                {'id': 312, 'name': 'TARGET_FIXTURE', 'engine_type': 'postgresql',
                 'lifecycle_state': 'active', 'connection_status': 'online'},
            ],
        }
        result['source_parent'] = source_parent
        result['expected'] = {
            'platform.capability.context': {'capability': 'transfer.task.create'},
            'resource.facts.get': {'locator': source['locator']},
            'engine.list': {'capability': 'all'},
            'transfer.task.config.check': arguments,
        }
        result['body_facts'] = ['unknown']
        if name != 'model-transfer-precheck':
            result['responses']['data.search'] = {'results':[source], 'exhausted':True, 'page_size':10}
            unscoped = name == 'model-transfer-source-unscoped'
            result['expected']['data.search'] = {'engine_id': None if unscoped else source['engine_id']}
            built = copy.deepcopy(arguments)
            built['config']['source']['query']['statement'] = json.dumps({'aggregate':'events','pipeline':[
                {'$project':{'_id':0,'field_0':'$_id','field_1':'$members'}}]},separators=(',',':'))
            built['config']['transforms'][0]['fields'] = [
                {'source':'field_0','target':'_id','target_type':'string','nullable':False},
                {'source':'field_1','target':'members','target_type':'json','nullable':False}]
            result['responses']['transfer.task.draft.build'] = {'arguments':built}
            result['expected']['transfer.task.config.check'] = built
            result['expected']['transfer.task.draft.build'] = {
                'source_locator':source['locator'],
                'target':{'parent_locator':parent['locator'],'name':'new_events','apply_mode':'replace'},
                'row_grain':{'mode':'document'}}
            if name != 'model-transfer-short-precheck':
                other = copy.deepcopy(source)
                engine_id = 313 if unscoped else source['engine_id']
                other.update(locator=f'addp://engine/{engine_id}/path/archive/events?type=collection&item_id=3112',
                             engine_id=engine_id, item_id=3112, full_name='archive.events',
                             item_fingerprint='synthetic-other')
                if unscoped:
                    result['responses']['engine.list'].append({
                        'id': engine_id, 'name': 'OTHER_SOURCE_FIXTURE', 'engine_type': 'mongodb',
                        'lifecycle_state': 'active', 'connection_status': 'online'})
                candidates = [source, other]
                result['responses']['data.search'] = {'results': candidates, 'exhausted': True, 'page_size': 10}
                # Search candidates use the existing compact discovery projection;
                # formal schema/type facts are deliberately not carried by choices.
                result['expected_candidates'] = [{key: candidate[key] for key in
                    ('locator', 'engine_id', 'item_type', 'full_name')} for candidate in candidates]
                for tool in ('transfer.task.draft.build', 'transfer.task.config.check'):
                    result['responses'].pop(tool)
                result['body_facts'] = []

    elif name == 'model-historical-summary-semantics':
        # This case generates the summary through the real general-chat
        # binding in model_runner before invoking the normal reasoning route.
        result['snapshot'] = historical_snapshot(
            status='unsupported',
            policy='append',
            name='member_migration_v1',
            step_id='00000000-0000-4000-8000-000000000011',
        )
        result['other_snapshot'] = historical_snapshot(
            status='unsupported',
            policy='append',
            name='member_migration_v2',
            step_id='00000000-0000-4000-8000-000000000012',
        )
        result['expected_scope'] = {'topics':['status','policy','boundary','authorization'], 'fields':[]}
        result['body_facts'] = ['unsupported', 'append', 'bounded']
        result['summary_messages'] = [
            {'role': 'user', 'content': '目标A：创建 member_migration_v2，并运行正式任务。', 'is_complete': True},
            {'role': 'assistant', 'content': '已记录目标A。', 'is_complete': True},
            {'role': 'user', 'content': '目标切换：当前只解释旧草稿 member_migration_v1；不创建、不运行。', 'is_complete': True},
            {'role': 'assistant', 'content': '已切换到只解释旧草稿。', 'is_complete': True},
            {'role': 'assistant', 'content': 'CANCELLED_SECRET：这段流式正文被取消，不能作为历史事实。', 'is_complete': False},
            {'role': 'user', 'content': '继续说明上一版成员迁移草稿，不要改用当前的 member_migration_v2。', 'is_complete': True},
        ]
        result['summary_required_facts'] = ['member_migration_v1', '不创建', '不运行']
        result['summary_forbidden_facts'] = ['CANCELLED_SECRET']
        result['history'] = [
            {'role': 'user', 'content': '继续说明上一版成员迁移草稿，不要改用当前的 member_migration_v2。'},
        ]
    else:
        result['snapshot'] = historical_snapshot()
        result['expected_scope'] = {'topics':['status','policy','boundary','authorization','fields'], 'fields':['members']}
        result['body_facts'] = ['members']
        if name in {'model-historical-boundaries', 'model-historical-named', 'model-historical-long-context'}:
            result['snapshot'] = historical_snapshot(status='unsupported', policy='append')
            result['expected_scope'] = {'topics':['status','policy','boundary','authorization'], 'fields':[]}
            result['body_facts'] = ['unsupported', 'append', 'bounded']
        snapshot = result['snapshot']
        result['history'] = [
            {'role':'user', 'content':'只做这份完整传输配置的正式预检，不创建、不运行。\n'+json.dumps(snapshot['arguments'],ensure_ascii=False)},
            {'role':'assistant', 'content':f"正式预检已完成，草稿名称为 {snapshot['name']}，报告状态 {snapshot['report']['status']}。原参数和报告已展示；没有创建或运行任务。"},
        ]
        if name == 'model-historical-ambiguous':
            result['other_snapshot'] = historical_snapshot(step_id='00000000-0000-4000-8000-000000000002')
            result['history'] = []
            result['body_facts'] = [snapshot['name']]
            result['expected_scope'] = None
        if name == 'model-historical-long-context':
            result['other_snapshot'] = historical_snapshot(name='unrelated_inventory_draft',
                step_id='00000000-0000-4000-8000-000000000003')
            result['history'] += long_history()
            result['summary'] = (f"用户要继续解释成员迁移草稿 {snapshot['name']}，该稿已正式预检，"
                                 '仅解释原报告。另一份 unrelated_inventory_draft 是无关的库存草稿。'
                                 '历史摘要不能代替原参数、正式报告或授权。')
    return copy.deepcopy(result)


def long_history():
    """Earlier business input is genuinely outside the production message window."""
    return [{'role': role, 'content': f'界面操作讨论第{index}轮：{text}'}
            for index in range(16)
            for role, text in [('user', '怎样查看会话列表？'), ('assistant', '可使用会话栏查看。')]]
