import copy
import json
import unittest
from agents.transfer_parameters import (
    BUILD_TOOL,
    canonicalize_build_field_paths,
    explicit_user_arguments,
    parameter_reference,
)
from agents.platform_conditions import CHECK_TOOL, CREATE_TOOL
from addp_common.client import Message
from tests.test_deerflow_runtime import _call
from tests.test_transfer_precheck_runtime import TransferPrecheckRuntimeTests as _RuntimeHarness
from tests.test_platform_conditions import platform_fixture


class ExplicitTransferParameterTests(unittest.TestCase):
    def test_canonicalizes_dotted_nested_names_from_observed_paths(self):
        arguments = {'fields': [
            {'path': ['career.topn'], 'target': 'career_topn'},
            {'path': ['entriedOutdoors', 'id'], 'target': 'entried_id'},
            {'path': ['unknown.dotted'], 'target': 'unknown'},
        ]}
        source = {'fact_tool': 'resource.facts.get', 'fields': [
            {'name': 'career.topn', 'path': ['career', 'topn']},
            {'name': 'entriedOutdoors.id', 'path': ['entriedOutdoors', 'id']},
        ]}
        normalized = canonicalize_build_field_paths(arguments, source)
        self.assertEqual(normalized['fields'][0]['path'], ['career', 'topn'])
        self.assertEqual(normalized['fields'][1]['path'], ['entriedOutdoors', 'id'])
        self.assertEqual(normalized['fields'][2]['path'], ['unknown.dotted'])
        self.assertEqual(arguments['fields'][0]['path'], ['career.topn'])

    def test_nested_grain_requires_one_matching_formal_path(self):
        arguments = {'fields': [{'path': ['a.b']}, {'path': [['a.b']]}],
                     'row_grain': {'mode': 'array_element', 'path': ['a.b']}}
        field = {'name': 'a.b', 'path': ['a', 'b']}
        fact = {'fact_tool': 'resource.facts.get', 'fields': [field]}
        result = canonicalize_build_field_paths(arguments, fact)
        self.assertEqual(result['row_grain']['path'], ['a', 'b'])
        self.assertEqual(result['fields'][1], arguments['fields'][1])
        self.assertEqual(arguments['row_grain']['path'], ['a.b'])
        for fields in ([field, field], [field, {'name': 'a.b'}], [{**field, 'path': ['a.b']}],
                       [{**field, 'path': ['a', 'other']}], [{**field, 'path': ['a', '']}], None):
            with self.subTest(fields=fields):
                self.assertEqual(canonicalize_build_field_paths(arguments, {**fact, 'fields': fields}), arguments)
        self.assertEqual(canonicalize_build_field_paths(arguments, {'fields': [field]}), arguments)

    def test_unique_complete_request_without_nested_recovery(self):
        arguments = platform_fixture()[3]
        text = json.dumps(arguments, ensure_ascii=False)
        for body in (text, '只检查\n' + text, '配置\n```json\n'+text+'\n```'):
            self.assertEqual(explicit_user_arguments(body), arguments)
        for body in (
            text+'\n'+text, '{"wrapper":'+text+',"unfinished":',
            '{"wrapper":'+text+'}', '['+text+']', text+'\n{"config":',
            '{"name":"duplicate","name":"duplicate","wrapper":'+text+'}',
            json.dumps(text), text[:-1], '{"name":"partial"}\n'+text,
        ):
            with self.subTest(body=body[:40]):
                self.assertIsNone(explicit_user_arguments(body))


class TransferParameterRuntimeTests(unittest.IsolatedAsyncioTestCase):
    def setUp(self):
        self.h = _RuntimeHarness()
        self.h.setUp()
        self.allowed = ['platform.capability.context', BUILD_TOOL, CHECK_TOOL, CREATE_TOOL]
        self.choices = {'name':'fixture', 'source_locator':self.h.arguments['config']['source']['locator'],
                        'target':{'parent_locator':self.h.arguments['config']['target']['parent_locator'], 'name':'target','apply_mode':'replace'},
                        'row_grain':{'mode':'document'},'fields':[{'path':['_id'],'target':'id'}]}

    def build_call(self):
        return _call(BUILD_TOOL, self.choices)

    def owner_checks(self):
        return [r for r in self.h.requests if r[1] == '/api/v1/transfer/task-config-checks']

    async def test_build_sends_observed_nested_path_segments_to_owner(self):
        locator = self.choices['source_locator']
        self.h.checkpoint['observed']['resources'][locator]['fields'] = [
            {'name': 'career.topn', 'path': ['career', 'topn'], 'type': 'array'},
            {'name': 'entriedOutdoors', 'path': ['entriedOutdoors'], 'type': 'array'},
            {'name': 'entriedOutdoors.id', 'path': ['entriedOutdoors', 'id'], 'type': 'string'},
            {'name': 'entriedOutdoors.title', 'path': ['entriedOutdoors', 'title'], 'type': 'string'},
        ]
        self.choices['fields'] = [
            {'path': ['career.topn'], 'target': 'career_topn'},
            {'path': ['entriedOutdoors', 'id'], 'target': 'entried_id'},
            {'path': ['entriedOutdoors.title'], 'target': 'entried_title'},
        ]
        self.choices['row_grain'] = {'mode': 'array_element', 'path': ['entriedOutdoors']}
        expected = copy.deepcopy(self.choices)
        expected['fields'][0]['path'] = ['career', 'topn']
        expected['fields'][2]['path'] = ['entriedOutdoors', 'title']
        config = self.h.arguments['config']
        config['target']['name'] = expected['target']['name']
        config['source']['query']['statement'] = json.dumps({'aggregate': 'events', 'pipeline': [
            {'$unwind': '$entriedOutdoors'},
            {'$project': {'_id': 0, 'field_0': '$career.topn', 'field_1': '$entriedOutdoors.id',
                          'field_2': '$entriedOutdoors.title'}},
        ]})
        config['transforms'][0]['fields'] = [
            {'source': f'field_{i}', 'target': choice['target'], 'target_type': 'string' if i else 'json'}
            for i, choice in enumerate(expected['fields'])
        ]
        events, _ = await self.h.run_factory([
            Message(role='assistant', tool_calls=[self.build_call()]),
            Message(role='assistant', tool_calls=[_call(CHECK_TOOL, copy.deepcopy(self.h.arguments))]),
        ], allowed=self.allowed, user_request='仅构建和预检，不创建、不运行。')
        builds = [r[2]['json'] for r in self.h.requests if r[1] == '/api/v1/transfer/task-config-drafts']
        starts = [e.payload['args'] for e in events if e.kind == 'tool_start' and e.payload['tool_name'] == BUILD_TOOL]
        self.assertEqual(builds, [expected])
        self.assertEqual(starts, builds)
        self.assertEqual([r[2]['json']['config'] for r in self.owner_checks()], [config])
        self.assertFalse(any(event.kind == 'run_failed' for event in events))
        self.assertEqual(self.h.writes(), [])

    async def test_constructed_arguments_remain_exact_and_audited(self):
        for present in (False,True):
            self.setUp()
            if present:
                self.h.arguments.update(description='  literal "description"  ',batch_size=500)
                self.h.arguments['config']['transforms'][0]['fields'].reverse()
            original = copy.deepcopy(self.h.arguments)
            events, _ = await self.h.run_factory([
                Message(role='assistant',tool_calls=[self.build_call()]),
                Message(role='assistant',tool_calls=[_call(CHECK_TOOL,copy.deepcopy(original))]),
            ],allowed=self.allowed)
            checks=self.owner_checks()
            self.assertEqual(len(checks),1)
            expected={**original,'description':original.get('description',''),'batch_size':original.get('batch_size',1000),
                      'task_type':'sync','schedule':'','enabled':False,'auto_scan_metadata':False}
            self.assertEqual(checks[0][2]['json'],expected)
            evidence=[e.payload['facts']['constructed_draft'] for e in events if e.kind=='checkpoint' and 'constructed_draft' in e.payload.get('facts',{})]
            self.assertEqual(len(evidence),1)
            self.assertEqual(evidence[0]['arguments'],original)
            checkpoint=[e.payload['checkpoint'] for e in events if e.kind=='checkpoint'][-1]
            self.assertEqual(set(checkpoint['parameter_source']),{'kind','id','digest'})
            self.assertNotIn('arguments',checkpoint['parameter_source'])
            starts={e.payload['tool_call_id'] for e in events if e.kind=='tool_start'}
            self.assertTrue(all(e.payload['tool_call_id'] in starts for e in events if e.kind=='tool_result'))
            self.assertEqual(self.h.writes(),[])

    async def test_changed_or_unbuilt_parameters_never_reach_precheck(self):
        for change in ('unbuilt','name','description','batch_size','order','query'):
            self.setUp()
            changed=copy.deepcopy(self.h.arguments)
            if change=='name':changed['name']='invented'
            elif change=='description':changed['description']='invented'
            elif change=='batch_size':changed['batch_size']=500
            elif change=='order':changed['config']['transforms'][0]['fields'].reverse()
            elif change=='query':changed['config']['source']['query']={'language':'mql','statement':'{"aggregate":"invented","pipeline":[]}'}
            responses=[] if change=='unbuilt' else [Message(role='assistant',tool_calls=[self.build_call()])]
            responses.append(Message(role='assistant',tool_calls=[_call(CHECK_TOOL,changed)]))
            events,_=await self.h.run_factory(responses,allowed=self.allowed)
            self.assertEqual(self.owner_checks(),[])
            self.assertTrue(any(e.kind=='run_failed' for e in events))
            starts={e.payload['tool_call_id'] for e in events if e.kind=='tool_start'}
            self.assertTrue(all(e.payload['tool_call_id'] in starts for e in events if e.kind=='tool_result'))

    async def test_failed_build_drops_same_batch_check_and_stops(self):
        self.h.build_status=502
        self.h.build_result={'error':'dependency unavailable','error_code':'draft_facts_unavailable'}
        events,client=await self.h.run_factory([Message(role='assistant',tool_calls=[
            _call(CHECK_TOOL,self.h.arguments),self.build_call(),_call(CREATE_TOOL,self.h.arguments),
        ])],allowed=self.allowed)
        self.assertEqual(len(client.calls),1)
        self.assertEqual(self.owner_checks(),[])
        self.assertEqual(self.h.writes(),[])
        self.assertTrue(any(e.kind=='run_failed' for e in events))

    async def test_user_supplied_complete_configuration_uses_same_exact_check(self):
        events,_=await self.h.run_factory([Message(role='assistant',tool_calls=[_call(CHECK_TOOL,self.h.arguments)])],
                                        allowed=self.allowed,user_request='按原参数只预检\n'+json.dumps(self.h.arguments))
        self.assertEqual(len(self.owner_checks()),1)
        self.assertFalse(any(r[1].endswith('task-config-drafts') for r in self.h.requests))

    async def test_clarification_restore_requires_the_bound_source(self):
        self.h.checkpoint['parameter_source']=parameter_reference('build','build-1',self.h.arguments)
        reads=[]
        async def read(reference):
            reads.append(copy.deepcopy(reference));return copy.deepcopy(self.h.arguments)
        events,_=await self.h.run_factory([Message(role='assistant',tool_calls=[_call(CHECK_TOOL,self.h.arguments)])],
                                        allowed=self.allowed,resuming=True,parameter_reader=read)
        self.assertEqual(len(reads),1)
        self.assertEqual(len(self.owner_checks()),1)
        self.h.requests.clear()
        async def corrupt(_):return {**self.h.arguments,'name':'different'}
        with self.assertRaisesRegex(ValueError,'source_invalid'):
            await self.h.run_factory([],allowed=self.allowed,resuming=True,parameter_reader=corrupt)
        self.assertEqual(self.owner_checks(),[])

    async def test_ambiguous_user_input_pauses_without_reconstructing_or_orphan_results(self):
        self.h.checkpoint['parameter_source_issue']=True
        events,_=await self.h.run_factory([Message(role='assistant',tool_calls=[self.build_call()])],allowed=self.allowed)
        self.assertEqual(self.owner_checks(),[])
        self.assertFalse(any(r[1].endswith('task-config-drafts') for r in self.h.requests))
        interaction=next(e for e in events if e.kind=='interaction_required')
        self.assertEqual(interaction.payload['reason'],'transfer_parameter_source')
        starts={e.payload['tool_call_id'] for e in events if e.kind=='tool_start'}
        self.assertTrue(all(e.payload['tool_call_id'] in starts for e in events if e.kind=='tool_result'))
        self.assertFalse(any(e.kind=='run_failed' for e in events))

    async def test_rejected_parameters_have_matching_ag_ui_and_persisted_steps(self):
        import uuid
        from types import SimpleNamespace
        from unittest.mock import AsyncMock, patch
        from ag_ui.core import RunAgentInput
        from api.chat import chat
        from tests.test_run_events import _MessageDB, _SessionContext

        changed={**self.h.arguments,'name':'changed'}
        runtime_events,_=await self.h.run_factory([
            Message(role='assistant',tool_calls=[self.build_call()]),
            Message(role='assistant',tool_calls=[_call(CHECK_TOOL,changed)]),
        ],allowed=self.allowed)
        async def stream(*_args,**_kwargs):
            for event in runtime_events:
                yield event
        db=_MessageDB()
        request=SimpleNamespace(state=SimpleNamespace(principal_id=1,tenant_id=1,token='fixture'),
                                headers={'accept-language':'en-US'},is_disconnected=AsyncMock(return_value=False))
        body=RunAgentInput.model_validate({'threadId':'12','runId':'protocol-source','state':{},'tools':[],
            'context':[],'forwardedProps':{},'messages':[{'id':'user-source','role':'user','content':'先给草稿'}]})
        with (
            patch('api.chat._get_owned_session',new=AsyncMock(return_value=SimpleNamespace(summary='',archived=False))),
            patch('api.chat._save_user_input',new=AsyncMock(return_value=[])),
            patch('api.chat.create_agent_run',new=AsyncMock(return_value=SimpleNamespace(id=uuid.uuid4(),checkpoint={}))),
            patch('api.chat._load_agent_history',new=AsyncMock(return_value=([{'role':'user','content':'先给草稿'}],1))),
            patch('api.chat.list_session_drafts',new=AsyncMock(return_value=[])),
            patch('api.chat.AsyncSessionLocal',return_value=_SessionContext(db)),
            patch('api.chat.set_run_context_metrics',new=AsyncMock()),
            patch('api.chat.create_run_step',new=AsyncMock(side_effect=lambda *_a,**_k:SimpleNamespace(id=uuid.uuid4()))) as created,
            patch('api.chat.complete_run_step',new=AsyncMock()) as completed,
            patch('api.chat.update_run_checkpoint',new=AsyncMock()),
            patch('api.chat.attach_step_facts',new=AsyncMock()) as facts,
            patch('api.chat.set_run_status',new=AsyncMock()),
            patch('api.chat.append_run_event',new=AsyncMock()),
            patch('api.chat.refresh_run_metrics',new=AsyncMock()),
            patch('api.chat.maybe_update_summary',new=AsyncMock()),
            patch('api.chat.stream_agent_response',new=stream),
        ):
            response=await chat(request,body,db=SimpleNamespace(commit=AsyncMock()))
            chunks=[chunk async for chunk in response.body_iterator]
        events=[json.loads(line[6:]) for chunk in chunks for line in chunk.splitlines() if line.startswith('data: ')]
        starts={event['toolCallId'] for event in events if event['type']=='TOOL_CALL_START'}
        results=[event for event in events if event['type']=='TOOL_CALL_RESULT']
        self.assertTrue(all(event['toolCallId'] in starts for event in results))
        self.assertEqual(created.await_count,completed.await_count)
        self.assertEqual(completed.await_args.kwargs['status'],'failed')
        self.assertEqual(completed.await_args.kwargs['error_code'],'transfer_parameter_source_mismatch')
        evidence=[call.kwargs['facts']['constructed_draft'] for call in facts.await_args_list if 'constructed_draft' in call.kwargs['facts']]
        self.assertEqual(evidence[0]['arguments'],self.h.arguments)
        self.assertEqual(events[-1]['type'],'RUN_ERROR')

    async def test_second_build_requires_a_new_user_instruction(self):
        events,_=await self.h.run_factory([
            Message(role='assistant',tool_calls=[self.build_call()]),
            Message(role='assistant',tool_calls=[self.build_call()]),
        ],allowed=self.allowed)
        builds=[r for r in self.h.requests if r[1].endswith('task-config-drafts')]
        self.assertEqual(len(builds),1)
        self.assertEqual(self.owner_checks(),[])
        self.assertTrue(any(e.kind=='run_failed' for e in events))

    async def test_supplied_original_configuration_cannot_be_rebuilt(self):
        events,_=await self.h.run_factory([Message(role='assistant',tool_calls=[self.build_call()])],
            allowed=self.allowed,user_request='按原参数只检查\n'+json.dumps(self.h.arguments))
        self.assertFalse(any(r[1].endswith('task-config-drafts') for r in self.h.requests))
        self.assertEqual(self.owner_checks(),[])
        self.assertTrue(any(e.kind=='run_failed' for e in events))

class TransferSourceSelectionRuntimeTests(unittest.IsolatedAsyncioTestCase):
    def setUp(self):
        import httpx
        self.h = _RuntimeHarness(); self.h.setUp()
        self.allowed = ['platform.capability.context', 'engine.list', 'data.search', BUILD_TOOL, CHECK_TOOL, CREATE_TOOL]
        self.engines = [
            {'id': 11, 'name': 'Synthetic Mongo', 'engine_type': 'mongodb', 'lifecycle_state': 'active', 'connection_status': 'online'},
            {'id': 12, 'name': 'Synthetic PostgreSQL', 'engine_type': 'postgresql', 'lifecycle_state': 'active', 'connection_status': 'online'},
        ]
        source = self.h.arguments['config']['source']['locator']
        self.locators = [source, 'addp://engine/11/path/demo/other?type=collection&item_id=43']
        self.h.checkpoint['observed']['resources'][source].update(engine_name='Synthetic Mongo', full_name='demo.events')
        self.choices = {'name':'fixture','source_locator':source,
            'target':{'parent_locator':self.h.arguments['config']['target']['parent_locator'],'name':'new_events','apply_mode':'replace'},
            'row_grain':{'mode':'document'},'fields':[{'path':['_id'],'target':'id'}]}
        original = self.h.transport
        async def transport(owner, method, path, **kwargs):
            if path == '/api/v1/system/engines':
                self.h.requests.append((method,path,copy.deepcopy(kwargs)))
                return httpx.Response(200,request=httpx.Request(method,'http://fixture'+path),json=self.engines)
            if path == '/api/v1/manager/search':
                self.h.requests.append((method,path,copy.deepcopy(kwargs)))
                rows=[{'locator':loc,'engine_id':11,'engine_name':'Synthetic Mongo','name':name,'full_name':'demo.'+name}
                      for loc,name in zip(self.locators,('events','other'))]
                return httpx.Response(200,request=httpx.Request(method,'http://fixture'+path),
                                      json={'data':{'results':rows,'exhausted':True,'page_size':kwargs['params']['page_size']}})
            return await original(owner,method,path,**kwargs)
        self.h.transport = transport

    def build_calls(self):
        return [x for x in self.h.requests if x[1]=='/api/v1/transfer/task-config-drafts']

    async def test_source_engine_choice_binds_resume_and_rechecks_visible_inventory(self):
        from agents.checkpoint import confirm_selection, normalize_checkpoint

        self.h.checkpoint['transfer_source_scope'] = {'engine_type': 'MongoDB'}
        self.engines.append({**self.engines[0], 'id': 13, 'name': 'Other Mongo'})
        events, client = await self.h.run_factory([], allowed=self.allowed)
        self.assertEqual(client.calls, [])
        options = next(e.payload['candidates'] for e in events if e.kind == 'interaction_required')
        self.assertEqual([(c['label'], c['value']) for c in options], [('Synthetic Mongo', 11), ('Other Mongo', 13)])
        self.assertFalse(any(r[1] == '/api/v1/manager/search' for r in self.h.requests))
        checkpoint = normalize_checkpoint(next(e.payload['checkpoint'] for e in reversed(events) if e.kind == 'checkpoint'))
        with self.assertRaisesRegex(ValueError, 'transfer_source_engine_not_observed'):
            confirm_selection(checkpoint, {'value': 12, 'candidate': {'transfer_source_engine_id': 12}})
        confirm_selection(checkpoint, options[0])

        self.h.checkpoint = checkpoint
        self.h.requests.clear()
        events, _ = await self.h.run_factory([Message(role='assistant', tool_calls=[
            _call('data.search', {'query': 'demo.events', 'engine_id': 12}),
        ])], allowed=self.allowed, resuming=True)
        reads = [(path, req.get('params')) for _, path, req in self.h.requests
                 if path in {'/api/v1/system/engines', '/api/v1/manager/search'}]
        self.assertEqual([path for path, _ in reads], ['/api/v1/system/engines', '/api/v1/manager/search'])
        self.assertEqual(reads[1][1]['engine_id'], 11)
        self.assertEqual(next(e.payload['args']['engine_id'] for e in events
                              if e.kind == 'tool_start' and e.payload['tool_name'] == 'data.search'), 11)

    async def test_reselected_engine_discards_old_collection_before_build(self):
        from agents.checkpoint import confirm_selection

        self.h.checkpoint['transfer_source_scope'] = {'engine_type': 'MongoDB'}
        events, _ = await self.search()
        checkpoint = next(e.payload['checkpoint'] for e in reversed(events) if e.kind == 'checkpoint')
        self.assertEqual(checkpoint['confirmed']['transfer_source_engine'], 11)
        candidates = next(e.payload['candidates'] for e in events if e.kind == 'interaction_required')
        confirm_selection(checkpoint, candidates[0])
        self.assertIn(self.locators[0], checkpoint['confirmed']['resources'])
        self.h.checkpoint = checkpoint

        self.engines[0] = {**self.engines[0], 'id': 13, 'name': 'Other Mongo'}
        self.h.requests.clear()
        events, _ = await self.h.run_factory([], allowed=self.allowed, resuming=True)
        options = next(e.payload['candidates'] for e in events if e.kind == 'interaction_required')
        self.assertEqual([c['value'] for c in options], [13])
        self.assertFalse(any(r[1] == '/api/v1/manager/search' for r in self.h.requests))
        checkpoint = next(e.payload['checkpoint'] for e in reversed(events) if e.kind == 'checkpoint')
        self.assertEqual(checkpoint['observed']['transfer_source_candidates'], [])
        self.assertNotIn(self.locators[0], checkpoint['confirmed']['resources'])
        confirm_selection(checkpoint, options[0])
        self.h.checkpoint = checkpoint

        events, _ = await self.h.run_factory([Message(role='assistant', tool_calls=[
            _call(BUILD_TOOL, self.choices), _call(CHECK_TOOL, self.h.arguments),
        ])], allowed=self.allowed, resuming=True)
        self.assertEqual(self.build_calls(), [])
        self.assertFalse(any(path.endswith('task-config-checks') for _, path, _ in self.h.requests))
        self.assertEqual(self.h.writes(), [])
        build_result = next(e for e in events if e.kind == 'tool_result' and e.payload['tool_name'] == BUILD_TOOL)
        self.assertEqual(build_result.payload['error_code'], 'transfer_source_engine_mismatch')
        self.assertEqual(next(e.payload['error_code'] for e in events if e.kind == 'run_failed'),
                         'transfer_source_engine_mismatch')

    async def search(self, batch=False):
        calls=[_call('data.search',{'query':'demo','engine_id':11})]
        if batch:calls.append(_call(BUILD_TOOL,self.choices))
        return await self.h.run_factory([Message(role='assistant',tool_calls=calls)],allowed=self.allowed)

    async def test_scoped_zero_waits_for_collection_text_before_resume(self):
        self.h.checkpoint['transfer_source_scope'] = {'engine_type': 'MongoDB'}
        locators = self.locators
        self.locators = []
        events, _ = await self.h.run_factory([Message(role='assistant', tool_calls=[
            _call('data.search', {'query': 'demo.missing'}),
        ])], allowed=self.allowed)
        interaction = next(e.payload for e in events if e.kind == 'interaction_required')
        self.assertEqual(interaction['reason'], 'transfer_source_not_found')
        self.assertIn('Synthetic Mongo', interaction['prompt'])
        self.assertIn('demo.missing', interaction['prompt'])
        self.assertEqual(interaction['candidates'], [])
        self.h.checkpoint = next(e.payload['checkpoint'] for e in reversed(events) if e.kind == 'checkpoint')

        self.locators = locators
        self.h.requests.clear()
        events, _ = await self.h.run_factory([Message(role='assistant', tool_calls=[
            _call('data.search', {'query': 'demo.events', 'engine_id': 12}),
        ])], allowed=self.allowed, user_request='集合是 demo.events', resuming=True)
        reads = [(path, req.get('params')) for _, path, req in self.h.requests
                 if path in {'/api/v1/system/engines', '/api/v1/manager/search'}]
        self.assertEqual([path for path, _ in reads], ['/api/v1/system/engines', '/api/v1/manager/search'])
        self.assertEqual(reads[1][1]['engine_id'], 11)
        self.assertEqual(reads[1][1]['q'], 'demo.events')
        self.assertEqual(next(e.payload['reason'] for e in events if e.kind == 'interaction_required'),
                         'transfer_source_selection')

    async def test_resumed_search_without_recorded_scope_stops_before_owner_reads(self):
        events, _ = await self.h.run_factory([Message(role='assistant', tool_calls=[
            _call('data.search', {'query': 'demo.events'}),
        ])], allowed=self.allowed, resuming=True)
        self.assertTrue(any(e.kind == 'text' and '新请求' in e.payload['delta'] for e in events))
        self.assertFalse(any(r[1] in {'/api/v1/system/engines', '/api/v1/manager/search'} for r in self.h.requests))

    async def test_multiple_candidates_pause_without_model_choice_and_drop_same_batch_build(self):
        for batch in (False,True):
            self.setUp()
            events,client=await self.search(batch)
            self.assertEqual(len(client.calls),1)
            self.assertEqual(self.build_calls(),[])
            interaction=next(e.payload for e in events if e.kind=='interaction_required')
            self.assertEqual(interaction['reason'],'transfer_source_selection')
            self.assertEqual([x['value'] for x in interaction['candidates']],self.locators)
            self.assertTrue(all('Synthetic Mongo' in x['label'] for x in interaction['candidates']))
            starts={e.payload['tool_call_id'] for e in events if e.kind=='tool_start'}
            self.assertTrue(all(e.payload['tool_call_id'] in starts for e in events if e.kind=='tool_result'))
            self.assertEqual(self.h.writes(),[])

    async def test_restored_unconfirmed_or_wrong_source_cannot_build(self):
        from agents.checkpoint import normalize_checkpoint,confirm_selection
        events,_=await self.search()
        checkpoint=next(e.payload['checkpoint'] for e in reversed(events) if e.kind=='checkpoint')
        for mode in ('none','wrong','exact'):
            self.h.requests.clear()
            self.h.checkpoint=normalize_checkpoint(checkpoint)
            if mode!='none':
                loc=self.locators[mode=='wrong']
                confirm_selection(self.h.checkpoint,{'candidate':{'locator':loc},'value':loc})
            responses=[Message(role='assistant',tool_calls=[_call(BUILD_TOOL,self.choices)])]
            if mode=='exact':responses.append(Message(role='assistant',tool_calls=[_call(CHECK_TOOL,self.h.arguments)]))
            events,_=await self.h.run_factory(responses,allowed=self.allowed,resuming=True)
            self.assertEqual(len(self.build_calls()),int(mode=='exact'))
            if mode!='exact':self.assertTrue(any(e.kind=='interaction_required' for e in events))

    async def test_one_candidate_does_not_force_selection(self):
        self.locators=self.locators[:1]
        events,_=await self.h.run_factory([
            Message(role='assistant',tool_calls=[_call('data.search',{'query':'events','engine_id':11})]),
            Message(role='assistant',tool_calls=[_call(BUILD_TOOL,self.choices)]),
            Message(role='assistant',tool_calls=[_call(CHECK_TOOL,self.h.arguments)]),
        ],allowed=self.allowed)
        self.assertEqual(len(self.build_calls()),1)
        self.assertFalse(any(e.kind=='interaction_required' for e in events))
