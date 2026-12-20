import unittest

from i18n import run_error_message


class RunErrorMessageTests(unittest.TestCase):
    def test_known_errors_have_safe_bilingual_messages(self):
        for language in ('zh-cn', 'en'):
            message = run_error_message(language, 'owner_api_error')
            self.assertTrue(message)
            self.assertNotIn('stack', message.lower())
            self.assertNotIn('traceback', message.lower())
            self.assertNotIn('owner response body', message.lower())

    def test_unknown_error_uses_generic_safe_message(self):
        self.assertEqual(
            run_error_message('zh-cn', 'unexpected_private_error'),
            '本轮运行已停止，请查看处理过程或重新发起请求。',
        )
        self.assertEqual(
            run_error_message('en', 'unexpected_private_error'),
            'This run stopped. Review the process or start a new request.',
        )
