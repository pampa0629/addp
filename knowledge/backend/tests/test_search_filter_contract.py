"""Public search-filter contract stays explicit before the API implementation lands.

This test intentionally reads only the checked-in contract document. It does not
pretend that the filter API already exists. The later implementation tests must
cover the same values and fail-closed rules against the real database path.
"""

import unittest
from pathlib import Path


CONTRACT = (
    Path(__file__).resolve().parents[2] / "docs" / "plan" / "知识库检索筛选契约.md"
).read_text(encoding="utf-8")


class TestSearchFilterContract(unittest.TestCase):
    def test_formats_use_the_existing_canonical_generation_field(self):
        self.assertIn("`pdf_generation.source_format`", CONTRACT)
        for value in ("`pdf`", "`text`", "`markdown`"):
            self.assertIn(value, CONTRACT)
        self.assertIn("不新增扩展名、MIME、magic bytes 或格式注册表", CONTRACT)

    def test_directory_filter_uses_library_binding_ids(self):
        self.assertIn("目录 ID 必须属于当前租户和当前知识库", CONTRACT)
        self.assertIn("`library_directory` 和 `library_document_directory`", CONTRACT)
        self.assertIn("目录名称、显示路径和客户端拼出的路径都不是权限或筛选身份", CONTRACT)

    def test_search_delivery_remains_active_only(self):
        self.assertIn("当前检索只交付 `active` generation", CONTRACT)
        for value in ("`building`", "`failed`", "`retired`"):
            self.assertIn(value, CONTRACT)
        self.assertIn("返回 400", CONTRACT)

    def test_filters_do_not_replace_permission_rechecks(self):
        for phrase in (
            "知识库成员关系",
            "Meta 核对目录可见性",
            "Security 开启时",
            "响应交付前复核 generation 仍为 `active`",
        ):
            self.assertIn(phrase, CONTRACT)
        self.assertIn("筛选只应减少候选集合，不能扩大用户原本可检索的集合", CONTRACT)

    def test_contract_does_not_claim_the_api_is_implemented(self):
        self.assertIn("当前文档不改变 API，不声称筛选功能已实现", CONTRACT)


if __name__ == "__main__":
    unittest.main()
