---
name: addp-publish-service
description: Publish a database table or SQL query as a RESTful data query service in the ADDP platform. Use this skill when the user wants to expose data from a storage engine (PostgreSQL, MySQL, etc.) as an HTTP API endpoint through the ADDP Service module.
---

# ADDP Publish Service

This is a documentation example for table and SQL query services. It does not register a tool or grant access. See the [ADDP skill contract](../addp-Skill规范.md) and [runtime skills](../../../skills/).

## Use this skill when

- User wants to publish a database table as an API
- User wants to expose query results as a data service
- User asks to "发布服务", "发布数据", "创建查询服务", or similar
- User wants to make data accessible via HTTP without writing backend code

## Do not use this skill when

- The source or target tenant is unknown, or the user lacks the required permissions.
- For maps, tiles, graph queries or external service registration, use the corresponding [Service guide](../../../service/README.md).

## Instructions

### Step 1: Authenticate

Use the caller’s authenticated session in the intended tenant. Follow [API test preparation](../../../service/docs/API测试指南.md#公共准备) for an isolated test. Never embed passwords or copy a session credential into the definition or report.

### Step 2: Find the engine ID

Resolve the registered engine and the exact source in the current tenant. Confirm the execution target and the operations it supports. Stop if the source is ambiguous.

### Step 3: (Optional) Verify the table exists

Use authorized catalog metadata to check the table and fields. Reading sample rows requires separate content access. A successful preview does not authorize publication.

### Step 4: Create the query service

Use the [query creation form](../../../service/docs/architecture/管理界面与模块协作.md#查询服务创建与详情) or the current [management API](../../../service/CLAUDE.md#核心-api). For a table, identify the exact resource. For SQL, bind the target and typed parameters explicitly. Confirm the frozen output, dependencies and stable ordering before submission.

### Step 5: Set access control

Confirm the intended audience and the actual consumption policy before enabling access. Keep definition management, source access and query execution permissions separate. Never broaden access to make a test pass.

### Step 6: Test the endpoint

Use the published service origin and the intended caller. Follow the [query protocol tests](../../../service/docs/testing/查询与要素协议.md) for `POST /api/query/:serviceName/query`. Check the actual data, protection, pagination and denial for unauthorized access. Verify export separately if authorized. Record any untested paths.

## Key Parameters

Use the [publication and execution contract](../../../service/docs/architecture/查询发布与执行.md) for source selection, defaults and consumer versions. Derive request fields from the current service definition.

## Service Management

Check the [registered operations](../../../service/backend/internal/api/router.go) and current version before editing. On conflict, read the latest definition and review the change. Delete only explicitly authorized test resources and verify the cleanup.

## Related Skills

See the [Service documentation](../../../service/README.md) for other service types and their acceptance criteria.
