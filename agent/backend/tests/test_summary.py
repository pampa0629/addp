import unittest
from contextlib import asynccontextmanager
from datetime import datetime, timedelta
from types import SimpleNamespace
from unittest.mock import AsyncMock, patch

from sqlalchemy import JSON, MetaData, create_engine
from sqlalchemy.dialects.postgresql import JSONB
from sqlalchemy.orm import Session as DatabaseSession

from agents.context import HISTORY_CHAR_LIMIT, HISTORY_MESSAGE_LIMIT, MESSAGE_CHAR_LIMIT
from api.chat import _load_agent_history, _load_retry_boundary_message
from services.runs import AgentRunStateError
from models.message import Message
from models.session import Session
from tests.test_session_tenant_isolation import AsyncDatabaseAdapter
from utils.summary import _build_summary_prompt, maybe_update_summary


class SummaryPersistenceTests(unittest.IsolatedAsyncioTestCase):
    """Real SQL predicates/commits in T1 SQLite; not PostgreSQL locking evidence."""

    def setUp(self):
        self.engine = create_engine('sqlite:///:memory:')
        metadata = MetaData()
        for model in (Session, Message):
            table = model.__table__.to_metadata(metadata)
            for column in table.columns:
                if isinstance(column.type, JSONB):
                    column.type = JSON()
        with self.engine.begin() as connection:
            connection.exec_driver_sql("ATTACH DATABASE ':memory:' AS agent")
            metadata.create_all(connection)
        with DatabaseSession(self.engine) as database:
            database.add_all([
                Session(id=1, user_id=7, tenant_id=10, title='summary', summary='existing goal'),
                Session(id=2, user_id=7, tenant_id=20, title='other tenant'),
            ])
            database.flush()
            database.add_all([Message(id=index, session_id=1, role='user' if index % 2 else 'assistant',
                content=f'complete-message-{index}' if index != 6 else 'cancelled-private-prefix',
                is_complete=index != 6) for index in range(1, 27)])
            database.add(Message(id=100, session_id=2, role='user', content='foreign-session-secret'))
            database.commit()

    def tearDown(self):
        self.engine.dispose()

    @asynccontextmanager
    async def database(self):
        class Adapter(AsyncDatabaseAdapter):
            async def get(self, model, identity):
                return self.database.get(model, identity)

            @asynccontextmanager
            async def begin(self):
                with self.database.begin():
                    yield

        with DatabaseSession(self.engine) as database:
            yield Adapter(database)

    def persisted(self):
        with DatabaseSession(self.engine) as database:
            session = database.get(Session, 1)
            return session.summary, session.summary_message_id

    def test_summary_prompt_preserves_switches_negation_and_cancel_boundary(self):
        messages = [
            SimpleNamespace(role='user', content='目标A：创建旧稿 old_draft。'),
            SimpleNamespace(role='user', content='目标切换：只解释新稿 new_draft，不创建、不运行。'),
        ]
        prompt, count = _build_summary_prompt(messages, '（无）')
        self.assertEqual(count, 2)
        self.assertIn('最新的明确用户目标', prompt)
        self.assertIn('不创建', prompt)
        self.assertIn('草稿名称、版本名、locator 和字段名原样保留', prompt)
        self.assertIn('取消、失败、断连或流式部分正文', prompt)

    async def test_cancelled_partial_message_never_reaches_summary_model(self):
        model = SimpleNamespace(ainvoke=AsyncMock(return_value=SimpleNamespace(content='safe summary')))
        with DatabaseSession(self.engine) as database:
            database.query(Message).filter_by(session_id=1).delete()
            database.add_all([
                Message(id=index, session_id=1, role='user', content=(
                    '切换到 old_draft，不创建、不运行。' if index == 1 else f'完整历史消息-{index}'
                ), is_complete=True)
                for index in range(1, 23)
            ] + [Message(id=23, session_id=1, role='assistant', content='CANCELLED_SECRET', is_complete=False)])
            database.commit()
        with patch('utils.summary.AsyncSessionLocal', new=self.database), \
             patch('utils.summary.get_llm', return_value=model):
            await maybe_update_summary(1)
        prompt = model.ainvoke.await_args.args[0][0].content
        self.assertNotIn('CANCELLED_SECRET', prompt)

    async def test_complete_messages_only_and_incremental_watermark_commit_together(self):
        model = SimpleNamespace(ainvoke=AsyncMock(return_value=SimpleNamespace(content='merged goal')))
        with patch('utils.summary.AsyncSessionLocal', new=self.database), \
             patch('utils.summary.get_llm', return_value=model) as get_llm:
            await maybe_update_summary(1)
            self.assertEqual(self.persisted(), ('merged goal', 5))
            prompt = model.ainvoke.call_args.args[0][0].content
            self.assertIn('existing goal', prompt)
            for index in range(1, 6):
                self.assertIn(f'complete-message-{index}\n', prompt)
            for hidden in ('cancelled-private-prefix', 'foreign-session-secret', 'complete-message-7'):
                self.assertNotIn(hidden, prompt)
            get_llm.assert_called_once_with(10, 'general-chat')
            with DatabaseSession(self.engine) as database:
                database.add_all([Message(id=index, session_id=1, role='user', content=f'complete-message-{index}')
                                  for index in (27, 28)])
                database.commit()
            await maybe_update_summary(1)
            self.assertEqual(self.persisted(), ('merged goal', 8))
            prompt = model.ainvoke.call_args.args[0][0].content
            self.assertIn('merged goal', prompt)
            self.assertIn('complete-message-7\n', prompt)
            self.assertIn('complete-message-8\n', prompt)
            self.assertNotIn('complete-message-1\n', prompt)
            self.assertNotIn('cancelled-private-prefix', prompt)

    async def test_summary_boundary_follows_the_same_order_as_recent_history(self):
        stamp = datetime(2026, 12, 1)
        with DatabaseSession(self.engine) as database:
            for index in range(1, 27):
                database.get(Message, index).created_at = stamp + timedelta(seconds=27-index)
            database.commit()
        model = SimpleNamespace(ainvoke=AsyncMock(return_value=SimpleNamespace(content='merged goal')))
        with patch('utils.summary.AsyncSessionLocal', new=self.database), \
             patch('utils.summary.get_llm', return_value=model):
            await maybe_update_summary(1)
            self.assertEqual(self.persisted(), ('merged goal', 22))
            prompt = model.ainvoke.await_args.args[0][0].content
            self.assertLess(prompt.index('complete-message-26'), prompt.index('complete-message-22'))
            self.assertNotIn('complete-message-21', prompt)
            with DatabaseSession(self.engine) as database:
                database.add(Message(id=27, session_id=1, role='user', content='newest',
                                     created_at=stamp + timedelta(minutes=1)))
                database.commit()
            await maybe_update_summary(1)
            self.assertEqual(self.persisted(), ('merged goal', 21))
            prompt = model.ainvoke.await_args.args[0][0].content
            self.assertIn('complete-message-21', prompt)
            self.assertNotIn('complete-message-22', prompt)
            self.assertNotIn('newest', prompt)

    async def test_empty_or_failed_model_preserves_summary_and_watermark_without_private_logs(self):
        for result in (SimpleNamespace(content='  '), RuntimeError('private-provider-error')):
            model = SimpleNamespace(ainvoke=AsyncMock())
            if isinstance(result, Exception):
                model.ainvoke.side_effect = result
            else:
                model.ainvoke.return_value = result
            with patch('utils.summary.AsyncSessionLocal', new=self.database), \
                 patch('utils.summary.get_llm', return_value=model), \
                 self.assertLogs('agent.summary') as logs:
                await maybe_update_summary(1)
            self.assertEqual(self.persisted(), ('existing goal', None))
            self.assertNotIn('private-provider-error', str(logs.output))

    async def test_backlog_bounds_prompt_and_advances_only_over_sent_messages(self):
        long_content = '界' * MESSAGE_CHAR_LIMIT + 'private-tail'
        with DatabaseSession(self.engine) as database:
            database.query(Message).filter_by(session_id=1).delete()
            database.add_all([
                Message(id=index, session_id=1, role='user',
                        content=f'item-{index} ' + (long_content if index <= 205 else 'short'))
                for index in range(201, 246)
            ])
            database.commit()
        model = SimpleNamespace(ainvoke=AsyncMock(return_value=SimpleNamespace(content='merged goal')))
        with patch('utils.summary.AsyncSessionLocal', new=self.database), \
             patch('utils.summary.get_llm', return_value=model):
            for last, count in ((203, 3), (223, 20), (225, 2)):
                await maybe_update_summary(1)
                self.assertEqual(self.persisted(), ('merged goal', last))
                prompt = model.ainvoke.await_args.args[0][0].content
                self.assertLessEqual(len(prompt), HISTORY_CHAR_LIMIT)
                self.assertEqual(prompt.count('用户: item-'), count)
                self.assertIn(f'用户: item-{last} ', prompt)
                self.assertNotIn(f'用户: item-{last + 1} ', prompt)
                self.assertNotIn('private-tail', prompt)
                if last == 203:
                    self.assertEqual(prompt.count('...[上下文已截断]'), 3)
                if last == 223:
                    self.assertIn('用户: item-204 ', prompt)
                    self.assertNotIn('用户: item-203 ', prompt)
            await maybe_update_summary(1)
            await maybe_update_summary(2)
            self.assertEqual(model.ainvoke.await_count, 3)
        with DatabaseSession(self.engine) as database:
            self.assertTrue(database.get(Message, 201).content.endswith('private-tail'))

    async def test_older_inflight_result_does_not_overwrite_newer_committed_summary(self):
        async def newer_result(_messages):
            with DatabaseSession(self.engine) as database:
                session = database.get(Session, 1)
                session.summary, session.summary_message_id = 'newer committed goal', 8
                database.commit()
            return SimpleNamespace(content='older inflight goal')
        model = SimpleNamespace(ainvoke=AsyncMock(side_effect=newer_result))
        with patch('utils.summary.AsyncSessionLocal', new=self.database), \
             patch('utils.summary.get_llm', return_value=model):
            await maybe_update_summary(1)
        self.assertEqual(self.persisted(), ('newer committed goal', 8))

    async def test_history_loader_excludes_partial_and_foreign_messages_before_window(self):
        async with self.database() as database:
            messages, total = await _load_agent_history(database, 1)
        self.assertEqual(total, 25)
        self.assertEqual(len(messages), HISTORY_MESSAGE_LIMIT)
        self.assertEqual(messages[0]['content'], 'complete-message-7')
        self.assertEqual(messages[-1]['content'], 'complete-message-26')
        self.assertNotIn('cancelled-private-prefix', str(messages))
        self.assertNotIn('foreign-session-secret', str(messages))

    async def test_retry_requires_unique_complete_user_message_in_same_session(self):
        run = SimpleNamespace(checkpoint={'submitted_message_id': 'original'})
        with DatabaseSession(self.engine) as db:
            for index in (2, 100):
                db.get(Message, index).protocol_message_id = 'original'
            db.commit()
        for index, complete, valid in [(3, False, False), (5, True, True), (7, True, False)]:
            with DatabaseSession(self.engine) as db:
                message = db.get(Message, index)
                message.protocol_message_id = 'original'
                message.is_complete = complete
                db.commit()
            async with self.database() as database:
                if valid:
                    original = await _load_retry_boundary_message(database, agent_run=run, session_id=1)
                    self.assertEqual(original.id, 5)
                else:
                    with self.assertRaises(AgentRunStateError):
                        await _load_retry_boundary_message(database, agent_run=run, session_id=1)

    async def test_history_loader_can_bound_retry_context_before_later_messages(self):
        async with self.database() as database:
            messages, total = await _load_agent_history(database, 1, max_message_id=12)
        self.assertEqual(total, 11)
        self.assertEqual(messages[-1]['content'], 'complete-message-12')
        self.assertNotIn('complete-message-13', str(messages))


if __name__ == "__main__":
    unittest.main()
