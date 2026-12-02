#!/usr/bin/env node
/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/

/**
 * 生成请求链路追踪的演示数据。
 *
 * 追踪元数据在主库（PostgreSQL），报文在日志库（ClickHouse）。这里不连
 * 数据库，只生成两份导入文件，再通过 docker exec 灌进容器：
 *
 *   node web/scripts/seed-request-trace.mjs
 *
 * 所有演示数据的 request_id 以 seed- 开头，重复执行会先清掉旧数据，
 * 不会污染真实请求记录。
 */

import { execFileSync } from 'node:child_process'
import { createHash } from 'node:crypto'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'

const PG_CONTAINER = process.env.PG_CONTAINER || 'postgres'
const PG_USER = process.env.PG_USER || 'root'
const PG_DATABASE = process.env.PG_DATABASE || 'new-api'
const CH_CONTAINER = process.env.CH_CONTAINER || 'clickhouse'
const CH_USER = process.env.CH_USER || 'default'
const CH_PASSWORD = process.env.CH_PASSWORD || '123456'
const CH_DATABASE = process.env.CH_DATABASE || 'new_api_logs'

const now = Date.now()
const MINUTE = 60 * 1000

const SEED_PREFIX = 'seed-'

function requestId(index) {
  return `${SEED_PREFIX}${String(index).padStart(4, '0')}-demo`
}

function headers(pairs) {
  return JSON.stringify(pairs)
}

const CLIENT_HEADERS = headers([
  ['Accept', 'application/json'],
  ['Authorization', '***'],
  ['Content-Type', 'application/json'],
  ['User-Agent', 'openai-python/1.55.3'],
])

const CLIENT_STREAM_HEADERS = headers([
  ['Accept', 'text/event-stream'],
  ['Authorization', '***'],
  ['Content-Type', 'application/json'],
  ['User-Agent', 'openai-node/4.68.0'],
])

const UPSTREAM_HEADERS = headers([
  ['Accept', 'application/json'],
  ['Authorization', '***'],
  ['Content-Type', 'application/json'],
  ['User-Agent', 'new-api/1.0'],
])

const UPSTREAM_RESPONSE_HEADERS = headers([
  ['Content-Type', 'application/json'],
  ['x-request-id', 'req_up_7f3c1a9b'],
  ['x-ratelimit-remaining-requests', '4999'],
])

const UPSTREAM_SSE_HEADERS = headers([
  ['Content-Type', 'text/event-stream'],
  ['x-request-id', 'req_up_stream_5c2e'],
])

const CLIENT_RESPONSE_HEADERS = headers([
  ['Content-Type', 'application/json'],
  ['x-oneapi-request-id', 'placeholder'],
])

const CLIENT_SSE_HEADERS = headers([
  ['Content-Type', 'text/event-stream'],
  ['Cache-Control', 'no-cache'],
  ['x-oneapi-request-id', 'placeholder'],
])

function sseBody(chunks) {
  return (
    chunks
      .map(
        (chunk) =>
          `data: ${JSON.stringify({
            id: 'chatcmpl-stream-1',
            object: 'chat.completion.chunk',
            created: 1796200000,
            model: 'gpt-4o-mini-2024-07-18',
            choices: [{ index: 0, delta: chunk, finish_reason: null }],
          })}`
      )
      .join('\n\n') + '\n\ndata: [DONE]\n\n'
  )
}

// ---------------------------------------------------------------------------
// 场景 1：非流式成功
// ---------------------------------------------------------------------------
const scenarioSuccess = {
  trace: {
    request_id: requestId(1),
    created_at: now - 42 * MINUTE,
    started_at: now - 42 * MINUTE,
    finished_at: now - 42 * MINUTE + 1240,
    duration_ms: 1240,
    user_id: 2,
    token_id: 12,
    username: 'demo-user',
    token_name: 'default',
    group: 'default',
    model_name: 'gpt-4o-mini',
    upstream_model: 'gpt-4o-mini-2024-07-18',
    request_method: 'POST',
    request_path: '/v1/chat/completions',
    client_ip: '172.18.0.1',
    is_stream: false,
    status: 'success',
    http_status: 200,
    attempt_count: 1,
    used_channels: '1',
    bytes_in: 412,
    bytes_out: 1186,
    error_code: '',
    error_message: '',
    node_name: 'new-api-node-1',
  },
  attempts: [
    {
      attempt_no: 0,
      started_at: now - 42 * MINUTE,
      finished_at: now - 42 * MINUTE + 1230,
      duration_ms: 1230,
      channel_id: 1,
      channel_name: 'OpenAI 官方',
      key_index: 0,
      upstream_method: 'POST',
      upstream_url: 'https://api.openai.com/v1/chat/completions',
      upstream_model: 'gpt-4o-mini-2024-07-18',
      upstream_status: 200,
      upstream_request_id: 'req_up_7f3c1a9b',
      client_bytes_from: 0,
      client_bytes_to: 1186,
      error_code: '',
      error_source: '',
      decision_action: 'stop',
      decision_reason: 'request_completed',
    },
  ],
  events: [
    ['request_received', -1, ''],
    ['attempt_started', 0, { channel_id: 1, channel_name: 'OpenAI 官方', key_index: 0 }],
    ['upstream_request_sent', 0, ''],
    ['upstream_response_received', 0, { status: 200, upstream_request_id: 'req_up_7f3c1a9b' }],
    ['attempt_succeeded', 0, { duration_ms: 1230 }],
  ],
  payloads: [
    {
      attempt_no: 0,
      payload_type: 'client_request',
      content_type: 'application/json',
      headers: CLIENT_HEADERS,
      body: JSON.stringify(
        {
          model: 'gpt-4o-mini',
          messages: [
            { role: 'system', content: '你是一个严谨的技术助理，回答尽量简洁。' },
            { role: 'user', content: '用三句话解释什么是向量数据库。' },
          ],
          temperature: 0.7,
          max_tokens: 512,
          stream: false,
        },
        null,
        2
      ),
    },
    {
      attempt_no: 0,
      payload_type: 'upstream_request',
      content_type: 'application/json',
      headers: UPSTREAM_HEADERS,
      body: JSON.stringify(
        {
          model: 'gpt-4o-mini-2024-07-18',
          messages: [
            { role: 'system', content: '你是一个严谨的技术助理，回答尽量简洁。' },
            { role: 'user', content: '用三句话解释什么是向量数据库。' },
          ],
          temperature: 0.7,
          max_tokens: 512,
          stream: false,
        },
        null,
        2
      ),
    },
    {
      attempt_no: 0,
      payload_type: 'upstream_response',
      content_type: 'application/json',
      headers: UPSTREAM_RESPONSE_HEADERS,
      body: JSON.stringify(
        {
          id: 'chatcmpl-A1b2C3d4',
          object: 'chat.completion',
          created: 1796200000,
          model: 'gpt-4o-mini-2024-07-18',
          choices: [
            {
              index: 0,
              message: {
                role: 'assistant',
                content:
                  '向量数据库是专门存储和检索高维向量的数据库系统。它把文本、图片等非结构化数据编码成向量，再通过近似最近邻搜索快速找到语义相近的内容。它常用于语义检索、推荐系统和 RAG 场景。',
              },
              finish_reason: 'stop',
            },
          ],
          usage: { prompt_tokens: 38, completion_tokens: 96, total_tokens: 134 },
        },
        null,
        2
      ),
    },
    {
      attempt_no: 0,
      payload_type: 'client_response',
      content_type: 'application/json',
      headers: CLIENT_RESPONSE_HEADERS,
      body: JSON.stringify(
        {
          id: 'chatcmpl-A1b2C3d4',
          object: 'chat.completion',
          created: 1796200000,
          model: 'gpt-4o-mini-2024-07-18',
          choices: [
            {
              index: 0,
              message: {
                role: 'assistant',
                content:
                  '向量数据库是专门存储和检索高维向量的数据库系统。它把文本、图片等非结构化数据编码成向量，再通过近似最近邻搜索快速找到语义相近的内容。它常用于语义检索、推荐系统和 RAG 场景。',
              },
              finish_reason: 'stop',
            },
          ],
          usage: { prompt_tokens: 38, completion_tokens: 96, total_tokens: 134 },
        },
        null,
        2
      ),
    },
  ],
}

// ---------------------------------------------------------------------------
// 场景 2：流式成功
// ---------------------------------------------------------------------------
const streamChunks = [
  { role: 'assistant', content: '' },
  { content: '第一' },
  { content: '条建议：' },
  { content: '先把' },
  { content: '接口' },
  { content: '超时' },
  { content: '调大。' },
  { content: '第二条：' },
  { content: '打开' },
  { content: '重试。' },
]

const scenarioStream = {
  trace: {
    request_id: requestId(2),
    created_at: now - 31 * MINUTE,
    started_at: now - 31 * MINUTE,
    finished_at: now - 31 * MINUTE + 4380,
    duration_ms: 4380,
    user_id: 2,
    token_id: 12,
    username: 'demo-user',
    token_name: 'default',
    group: 'default',
    model_name: 'gpt-4o-mini',
    upstream_model: 'gpt-4o-mini-2024-07-18',
    request_method: 'POST',
    request_path: '/v1/chat/completions',
    client_ip: '172.18.0.1',
    is_stream: true,
    status: 'success',
    http_status: 200,
    attempt_count: 1,
    used_channels: '1',
    bytes_in: 388,
    bytes_out: 2104,
    error_code: '',
    error_message: '',
    node_name: 'new-api-node-1',
  },
  attempts: [
    {
      attempt_no: 0,
      started_at: now - 31 * MINUTE,
      finished_at: now - 31 * MINUTE + 4380,
      duration_ms: 4380,
      channel_id: 1,
      channel_name: 'OpenAI 官方',
      key_index: 0,
      upstream_method: 'POST',
      upstream_url: 'https://api.openai.com/v1/chat/completions',
      upstream_model: 'gpt-4o-mini-2024-07-18',
      upstream_status: 200,
      upstream_request_id: 'req_up_stream_5c2e',
      client_bytes_from: 0,
      client_bytes_to: 2104,
      error_code: '',
      error_source: '',
      decision_action: 'stop',
      decision_reason: 'request_completed',
    },
  ],
  events: [
    ['request_received', -1, ''],
    ['attempt_started', 0, { channel_id: 1, channel_name: 'OpenAI 官方', key_index: 0 }],
    ['upstream_request_sent', 0, ''],
    ['upstream_response_received', 0, { status: 200, upstream_request_id: 'req_up_stream_5c2e' }],
    ['attempt_succeeded', 0, { duration_ms: 4380 }],
  ],
  payloads: [
    {
      attempt_no: 0,
      payload_type: 'client_request',
      content_type: 'application/json',
      headers: CLIENT_STREAM_HEADERS,
      body: JSON.stringify(
        {
          model: 'gpt-4o-mini',
          messages: [
            { role: 'user', content: '给我两条排查上游超时的建议。' },
          ],
          stream: true,
          stream_options: { include_usage: true },
        },
        null,
        2
      ),
    },
    {
      attempt_no: 0,
      payload_type: 'upstream_request',
      content_type: 'application/json',
      headers: UPSTREAM_HEADERS,
      body: JSON.stringify(
        {
          model: 'gpt-4o-mini-2024-07-18',
          messages: [
            { role: 'user', content: '给我两条排查上游超时的建议。' },
          ],
          stream: true,
          stream_options: { include_usage: true },
        },
        null,
        2
      ),
    },
    {
      attempt_no: 0,
      payload_type: 'upstream_response',
      content_type: 'text/event-stream',
      headers: UPSTREAM_SSE_HEADERS,
      body: sseBody(streamChunks),
    },
    {
      attempt_no: 0,
      payload_type: 'client_response',
      content_type: 'text/event-stream',
      headers: CLIENT_SSE_HEADERS,
      body: sseBody(streamChunks),
    },
  ],
}

// ---------------------------------------------------------------------------
// 场景 3：两次失败后重试成功
// ---------------------------------------------------------------------------
const scenarioRetry = {
  trace: {
    request_id: requestId(3),
    created_at: now - 18 * MINUTE,
    started_at: now - 18 * MINUTE,
    finished_at: now - 18 * MINUTE + 6120,
    duration_ms: 6120,
    user_id: 7,
    token_id: 33,
    username: 'ops-team',
    token_name: 'batch-job',
    group: 'vip',
    model_name: 'claude-3-5-sonnet',
    upstream_model: 'claude-3-5-sonnet-20241022',
    request_method: 'POST',
    request_path: '/v1/messages',
    client_ip: '10.8.12.44',
    is_stream: false,
    status: 'success',
    http_status: 200,
    attempt_count: 3,
    used_channels: '3->5->2',
    bytes_in: 726,
    bytes_out: 1544,
    error_code: '',
    error_message: '',
    node_name: 'new-api-node-1',
  },
  attempts: [
    {
      attempt_no: 0,
      started_at: now - 18 * MINUTE,
      finished_at: now - 18 * MINUTE + 820,
      duration_ms: 820,
      channel_id: 3,
      channel_name: 'Claude 官方',
      key_index: 0,
      upstream_method: 'POST',
      upstream_url: 'https://api.anthropic.com/v1/messages',
      upstream_model: 'claude-3-5-sonnet-20241022',
      upstream_status: 429,
      upstream_request_id: 'req_anthropic_1',
      client_bytes_from: 0,
      client_bytes_to: 0,
      error_code: 'rate_limit_exceeded',
      error_source: 'upstream',
      decision_action: 'retry',
      decision_reason: 'rate_limit',
    },
    {
      attempt_no: 1,
      started_at: now - 18 * MINUTE + 900,
      finished_at: now - 18 * MINUTE + 2380,
      duration_ms: 1480,
      channel_id: 5,
      channel_name: 'Azure 备用',
      key_index: 1,
      upstream_method: 'POST',
      upstream_url: 'https://backup.example.com/v1/messages',
      upstream_model: 'claude-3-5-sonnet',
      upstream_status: 502,
      upstream_request_id: 'req_azure_9',
      client_bytes_from: 0,
      client_bytes_to: 0,
      error_code: 'bad_gateway',
      error_source: 'upstream',
      decision_action: 'retry',
      decision_reason: 'server_error',
    },
    {
      attempt_no: 2,
      started_at: now - 18 * MINUTE + 2500,
      finished_at: now - 18 * MINUTE + 6120,
      duration_ms: 3620,
      channel_id: 2,
      channel_name: 'OpenAI 备用',
      key_index: 0,
      upstream_method: 'POST',
      upstream_url: 'https://api.openai.com/v1/chat/completions',
      upstream_model: 'gpt-4o',
      upstream_status: 200,
      upstream_request_id: 'req_openai_77',
      client_bytes_from: 0,
      client_bytes_to: 1544,
      error_code: '',
      error_source: '',
      decision_action: 'stop',
      decision_reason: 'request_completed',
    },
  ],
  events: [
    ['request_received', -1, ''],
    ['attempt_started', 0, { channel_id: 3, channel_name: 'Claude 官方', key_index: 0 }],
    ['upstream_request_sent', 0, ''],
    ['upstream_response_received', 0, { status: 429 }],
    ['attempt_failed', 0, { duration_ms: 820 }],
    ['retry_decided', 0, { reason: 'rate_limit', source: 'upstream' }],
    ['attempt_started', 1, { channel_id: 5, channel_name: 'Azure 备用', key_index: 1 }],
    ['upstream_request_sent', 1, ''],
    ['upstream_response_received', 1, { status: 502 }],
    ['attempt_failed', 1, { duration_ms: 1480 }],
    ['retry_decided', 1, { reason: 'server_error', source: 'upstream' }],
    ['attempt_started', 2, { channel_id: 2, channel_name: 'OpenAI 备用', key_index: 0 }],
    ['upstream_request_sent', 2, ''],
    ['upstream_response_received', 2, { status: 200 }],
    ['attempt_succeeded', 2, { duration_ms: 3620 }],
  ],
  payloads: [
    {
      attempt_no: 0,
      payload_type: 'client_request',
      content_type: 'application/json',
      headers: CLIENT_HEADERS,
      body: JSON.stringify(
        {
          model: 'claude-3-5-sonnet',
          max_tokens: 1024,
          messages: [{ role: 'user', content: '把这段日志按时间排序并找出异常。' }],
        },
        null,
        2
      ),
    },
    {
      attempt_no: 0,
      payload_type: 'upstream_request',
      content_type: 'application/json',
      headers: UPSTREAM_HEADERS,
      body: JSON.stringify(
        {
          model: 'claude-3-5-sonnet-20241022',
          max_tokens: 1024,
          messages: [{ role: 'user', content: '把这段日志按时间排序并找出异常。' }],
        },
        null,
        2
      ),
    },
    {
      attempt_no: 0,
      payload_type: 'upstream_response',
      content_type: 'application/json',
      headers: UPSTREAM_RESPONSE_HEADERS,
      body: JSON.stringify(
        {
          type: 'error',
          error: {
            type: 'rate_limit_error',
            message: 'Number of request tokens has exceeded your per-minute rate limit.',
          },
        },
        null,
        2
      ),
    },
    {
      attempt_no: 1,
      payload_type: 'upstream_request',
      content_type: 'application/json',
      headers: UPSTREAM_HEADERS,
      body: JSON.stringify(
        {
          model: 'claude-3-5-sonnet',
          max_tokens: 1024,
          messages: [{ role: 'user', content: '把这段日志按时间排序并找出异常。' }],
        },
        null,
        2
      ),
    },
    {
      attempt_no: 1,
      payload_type: 'upstream_response',
      content_type: 'text/html',
      headers: UPSTREAM_RESPONSE_HEADERS,
      body: '<html><head><title>502 Bad Gateway</title></head><body><h1>502 Bad Gateway</h1></body></html>',
    },
    {
      attempt_no: 2,
      payload_type: 'upstream_request',
      content_type: 'application/json',
      headers: UPSTREAM_HEADERS,
      body: JSON.stringify(
        {
          model: 'gpt-4o',
          messages: [{ role: 'user', content: '把这段日志按时间排序并找出异常。' }],
        },
        null,
        2
      ),
    },
    {
      attempt_no: 2,
      payload_type: 'upstream_response',
      content_type: 'application/json',
      headers: UPSTREAM_RESPONSE_HEADERS,
      body: JSON.stringify(
        {
          id: 'chatcmpl-retry-ok',
          object: 'chat.completion',
          model: 'gpt-4o',
          choices: [
            {
              index: 0,
              message: { role: 'assistant', content: '已按时间排序，异常出现在 03:12 的 502 与 03:15 的 429。' },
              finish_reason: 'stop',
            },
          ],
          usage: { prompt_tokens: 120, completion_tokens: 64, total_tokens: 184 },
        },
        null,
        2
      ),
    },
    {
      attempt_no: 2,
      payload_type: 'client_response',
      content_type: 'application/json',
      headers: CLIENT_RESPONSE_HEADERS,
      body: JSON.stringify(
        {
          id: 'chatcmpl-retry-ok',
          object: 'chat.completion',
          model: 'claude-3-5-sonnet',
          choices: [
            {
              index: 0,
              message: { role: 'assistant', content: '已按时间排序，异常出现在 03:12 的 502 与 03:15 的 429。' },
              finish_reason: 'stop',
            },
          ],
          usage: { prompt_tokens: 120, completion_tokens: 64, total_tokens: 184 },
        },
        null,
        2
      ),
    },
  ],
}

// ---------------------------------------------------------------------------
// 场景 4：鉴权失败（中间件直接拒绝，没有上游调用）
// ---------------------------------------------------------------------------
const scenarioUnauthorized = {
  trace: {
    request_id: requestId(4),
    created_at: now - 12 * MINUTE,
    started_at: now - 12 * MINUTE,
    finished_at: now - 12 * MINUTE + 3,
    duration_ms: 3,
    user_id: 0,
    token_id: 0,
    username: '',
    token_name: '',
    group: '',
    model_name: 'gpt-4o-mini',
    upstream_model: '',
    request_method: 'POST',
    request_path: '/v1/chat/completions',
    client_ip: '203.0.113.9',
    is_stream: false,
    status: 'failed',
    http_status: 401,
    attempt_count: 0,
    used_channels: '',
    bytes_in: 67,
    bytes_out: 124,
    error_code: '',
    error_message: '',
    node_name: 'new-api-node-1',
  },
  attempts: [],
  events: [['request_received', -1, '']],
  payloads: [
    {
      attempt_no: 0,
      payload_type: 'client_request',
      content_type: 'application/json',
      headers: headers([
        ['Authorization', '***'],
        ['Content-Type', 'application/json'],
        ['User-Agent', 'curl/8.5.0'],
      ]),
      body: '{"model":"gpt-4o-mini","messages":[{"role":"user","content":"hi"}]}',
    },
    {
      attempt_no: 0,
      payload_type: 'client_response',
      content_type: 'application/json',
      headers: CLIENT_RESPONSE_HEADERS,
      body: JSON.stringify(
        {
          error: {
            message: '无效的令牌 (request id: 20261202170812demo)',
            type: 'new_api_error',
            code: 'invalid_api_key',
          },
        },
        null,
        2
      ),
    },
  ],
}

// ---------------------------------------------------------------------------
// 场景 5：流式部分返回（已写回客户端后中断）
// ---------------------------------------------------------------------------
const partialChunks = [{ role: 'assistant', content: '' }, { content: '正在' }, { content: '处理' }]

const scenarioPartial = {
  trace: {
    request_id: requestId(5),
    created_at: now - 6 * MINUTE,
    started_at: now - 6 * MINUTE,
    finished_at: now - 6 * MINUTE + 2210,
    duration_ms: 2210,
    user_id: 9,
    token_id: 41,
    username: 'qa-bot',
    token_name: 'e2e-suite',
    group: 'default',
    model_name: 'gpt-4o',
    upstream_model: 'gpt-4o-2024-08-06',
    request_method: 'POST',
    request_path: '/v1/chat/completions',
    client_ip: '172.18.0.1',
    is_stream: true,
    status: 'partial',
    http_status: 500,
    attempt_count: 2,
    used_channels: '1->4',
    bytes_in: 355,
    bytes_out: 486,
    error_code: 'upstream_error',
    error_message: 'upstream stream interrupted: unexpected EOF',
    node_name: 'new-api-node-1',
  },
  attempts: [
    {
      attempt_no: 0,
      started_at: now - 6 * MINUTE,
      finished_at: now - 6 * MINUTE + 1300,
      duration_ms: 1300,
      channel_id: 1,
      channel_name: 'OpenAI 官方',
      key_index: 0,
      upstream_method: 'POST',
      upstream_url: 'https://api.openai.com/v1/chat/completions',
      upstream_model: 'gpt-4o-2024-08-06',
      upstream_status: 200,
      upstream_request_id: 'req_partial_1',
      client_bytes_from: 0,
      client_bytes_to: 486,
      error_code: 'stream_interrupted',
      error_source: 'upstream',
      decision_action: 'retry',
      decision_reason: 'stream_interrupted',
    },
    {
      attempt_no: 1,
      started_at: now - 6 * MINUTE + 1400,
      finished_at: now - 6 * MINUTE + 2210,
      duration_ms: 810,
      channel_id: 4,
      channel_name: 'OpenAI 备用 2',
      key_index: 0,
      upstream_method: 'POST',
      upstream_url: 'https://api2.example.com/v1/chat/completions',
      upstream_model: 'gpt-4o',
      upstream_status: 503,
      upstream_request_id: '',
      client_bytes_from: 486,
      client_bytes_to: 486,
      error_code: 'service_unavailable',
      error_source: 'upstream',
      decision_action: 'stop',
      decision_reason: 'no_available_channel',
    },
  ],
  events: [
    ['request_received', -1, ''],
    ['attempt_started', 0, { channel_id: 1, channel_name: 'OpenAI 官方', key_index: 0 }],
    ['upstream_request_sent', 0, ''],
    ['upstream_response_received', 0, { status: 200 }],
    ['attempt_failed', 0, { duration_ms: 1300 }],
    ['retry_decided', 0, { reason: 'stream_interrupted', source: 'upstream' }],
    ['attempt_started', 1, { channel_id: 4, channel_name: 'OpenAI 备用 2', key_index: 0 }],
    ['upstream_request_sent', 1, ''],
    ['upstream_response_received', 1, { status: 503 }],
    ['attempt_failed', 1, { duration_ms: 810 }],
    ['stream_interrupted', -1, { written_bytes: 486 }],
  ],
  payloads: [
    {
      attempt_no: 0,
      payload_type: 'client_request',
      content_type: 'application/json',
      headers: CLIENT_STREAM_HEADERS,
      body: JSON.stringify(
        { model: 'gpt-4o', messages: [{ role: 'user', content: '写一段 500 字的说明。' }], stream: true },
        null,
        2
      ),
    },
    {
      attempt_no: 0,
      payload_type: 'upstream_request',
      content_type: 'application/json',
      headers: UPSTREAM_HEADERS,
      body: JSON.stringify(
        { model: 'gpt-4o-2024-08-06', messages: [{ role: 'user', content: '写一段 500 字的说明。' }], stream: true },
        null,
        2
      ),
    },
    {
      attempt_no: 0,
      payload_type: 'upstream_response',
      content_type: 'text/event-stream',
      headers: UPSTREAM_SSE_HEADERS,
      body: sseBody(partialChunks),
      truncated: true,
    },
    {
      attempt_no: 1,
      payload_type: 'upstream_request',
      content_type: 'application/json',
      headers: UPSTREAM_HEADERS,
      body: JSON.stringify(
        { model: 'gpt-4o', messages: [{ role: 'user', content: '写一段 500 字的说明。' }], stream: true },
        null,
        2
      ),
    },
    {
      attempt_no: 1,
      payload_type: 'upstream_response',
      content_type: 'text/plain',
      headers: UPSTREAM_RESPONSE_HEADERS,
      body: 'Service Unavailable',
    },
    {
      attempt_no: 0,
      payload_type: 'client_response',
      content_type: 'text/event-stream',
      headers: CLIENT_SSE_HEADERS,
      body:
        sseBody(partialChunks) +
        '\n\ndata: {"error":{"message":"upstream stream interrupted","type":"new_api_error"}}\n\n',
      truncated: true,
    },
  ],
}

// ---------------------------------------------------------------------------
// 场景 6：客户端断开
// ---------------------------------------------------------------------------
const scenarioCancelled = {
  trace: {
    request_id: requestId(6),
    created_at: now - 3 * MINUTE,
    started_at: now - 3 * MINUTE,
    finished_at: now - 3 * MINUTE + 5400,
    duration_ms: 5400,
    user_id: 4,
    token_id: 8,
    username: 'demo-user',
    token_name: 'default',
    group: 'default',
    model_name: 'gpt-4o-mini',
    upstream_model: 'gpt-4o-mini-2024-07-18',
    request_method: 'POST',
    request_path: '/v1/chat/completions',
    client_ip: '172.18.0.1',
    is_stream: true,
    status: 'cancelled',
    http_status: 499,
    attempt_count: 1,
    used_channels: '1',
    bytes_in: 402,
    bytes_out: 640,
    error_code: '',
    error_message: 'client closed connection',
    node_name: 'new-api-node-1',
  },
  attempts: [
    {
      attempt_no: 0,
      started_at: now - 3 * MINUTE,
      finished_at: now - 3 * MINUTE + 5400,
      duration_ms: 5400,
      channel_id: 1,
      channel_name: 'OpenAI 官方',
      key_index: 0,
      upstream_method: 'POST',
      upstream_url: 'https://api.openai.com/v1/chat/completions',
      upstream_model: 'gpt-4o-mini-2024-07-18',
      upstream_status: 200,
      upstream_request_id: 'req_cancel_3',
      client_bytes_from: 0,
      client_bytes_to: 640,
      error_code: 'client_cancelled',
      error_source: 'client',
      decision_action: 'stop',
      decision_reason: 'client_cancelled',
    },
  ],
  events: [
    ['request_received', -1, ''],
    ['attempt_started', 0, { channel_id: 1, channel_name: 'OpenAI 官方', key_index: 0 }],
    ['upstream_request_sent', 0, ''],
    ['upstream_response_received', 0, { status: 200 }],
    ['client_disconnected', -1, { written_bytes: 640 }],
  ],
  payloads: [
    {
      attempt_no: 0,
      payload_type: 'client_request',
      content_type: 'application/json',
      headers: CLIENT_STREAM_HEADERS,
      body: JSON.stringify(
        { model: 'gpt-4o-mini', messages: [{ role: 'user', content: '讲个很长的故事。' }], stream: true },
        null,
        2
      ),
    },
    {
      attempt_no: 0,
      payload_type: 'upstream_request',
      content_type: 'application/json',
      headers: UPSTREAM_HEADERS,
      body: JSON.stringify(
        { model: 'gpt-4o-mini-2024-07-18', messages: [{ role: 'user', content: '讲个很长的故事。' }], stream: true },
        null,
        2
      ),
    },
    {
      attempt_no: 0,
      payload_type: 'upstream_response',
      content_type: 'text/event-stream',
      headers: UPSTREAM_SSE_HEADERS,
      body: sseBody([{ role: 'assistant', content: '' }, { content: '从前' }, { content: '有座山…' }]),
      truncated: true,
    },
    {
      attempt_no: 0,
      payload_type: 'client_response',
      content_type: 'text/event-stream',
      headers: CLIENT_SSE_HEADERS,
      body: sseBody([{ role: 'assistant', content: '' }, { content: '从前' }, { content: '有座山…' }]),
      truncated: true,
    },
  ],
}

// ---------------------------------------------------------------------------
// 场景 7：大报文（内联图片已裁剪 + 报文截断）
// ---------------------------------------------------------------------------
const imagePlaceholder = {
  type: 'inline_media',
  mime: 'image/png',
  bytes: 1843200,
  sha256: '9f2c41d7ab3e5c68',
}

const scenarioLarge = {
  trace: {
    request_id: requestId(7),
    created_at: now - 1 * MINUTE,
    started_at: now - 1 * MINUTE,
    finished_at: now - 1 * MINUTE + 3100,
    duration_ms: 3100,
    user_id: 2,
    token_id: 12,
    username: 'demo-user',
    token_name: 'default',
    group: 'default',
    model_name: 'gpt-4o',
    upstream_model: 'gpt-4o-2024-08-06',
    request_method: 'POST',
    request_path: '/v1/chat/completions',
    client_ip: '172.18.0.1',
    is_stream: false,
    status: 'success',
    http_status: 200,
    attempt_count: 1,
    used_channels: '1',
    bytes_in: 1843100,
    bytes_out: 892,
    error_code: '',
    error_message: '',
    node_name: 'new-api-node-1',
  },
  attempts: [
    {
      attempt_no: 0,
      started_at: now - 1 * MINUTE,
      finished_at: now - 1 * MINUTE + 3100,
      duration_ms: 3100,
      channel_id: 1,
      channel_name: 'OpenAI 官方',
      key_index: 0,
      upstream_method: 'POST',
      upstream_url: 'https://api.openai.com/v1/chat/completions',
      upstream_model: 'gpt-4o-2024-08-06',
      upstream_status: 200,
      upstream_request_id: 'req_vision_88',
      client_bytes_from: 0,
      client_bytes_to: 892,
      error_code: '',
      error_source: '',
      decision_action: 'stop',
      decision_reason: 'request_completed',
    },
  ],
  events: [
    ['request_received', -1, ''],
    ['attempt_started', 0, { channel_id: 1, channel_name: 'OpenAI 官方', key_index: 0 }],
    ['upstream_request_sent', 0, ''],
    ['upstream_response_received', 0, { status: 200 }],
    ['attempt_succeeded', 0, { duration_ms: 3100 }],
  ],
  payloads: [
    {
      attempt_no: 0,
      payload_type: 'client_request',
      content_type: 'application/json',
      headers: CLIENT_HEADERS,
      body: JSON.stringify(
        {
          model: 'gpt-4o',
          messages: [
            {
              role: 'user',
              content: [
                { type: 'text', text: '这张图里有几个按钮？' },
                { type: 'image_url', image_url: { url: imagePlaceholder } },
              ],
            },
          ],
        },
        null,
        2
      ),
    },
    {
      attempt_no: 0,
      payload_type: 'upstream_request',
      content_type: 'application/json',
      headers: UPSTREAM_HEADERS,
      body: JSON.stringify(
        {
          model: 'gpt-4o-2024-08-06',
          messages: [
            {
              role: 'user',
              content: [
                { type: 'text', text: '这张图里有几个按钮？' },
                { type: 'image_url', image_url: { url: imagePlaceholder } },
              ],
            },
          ],
        },
        null,
        2
      ),
    },
    {
      attempt_no: 0,
      payload_type: 'upstream_response',
      content_type: 'application/json',
      headers: UPSTREAM_RESPONSE_HEADERS,
      body: JSON.stringify(
        {
          id: 'chatcmpl-vision-1',
          object: 'chat.completion',
          model: 'gpt-4o-2024-08-06',
          choices: [
            { index: 0, message: { role: 'assistant', content: '图中共有 3 个按钮。' }, finish_reason: 'stop' },
          ],
          usage: { prompt_tokens: 1204, completion_tokens: 12, total_tokens: 1216 },
        },
        null,
        2
      ),
    },
    {
      attempt_no: 0,
      payload_type: 'client_response',
      content_type: 'application/json',
      headers: CLIENT_RESPONSE_HEADERS,
      body:
        JSON.stringify(
          {
            id: 'chatcmpl-vision-1',
            object: 'chat.completion',
            model: 'gpt-4o',
            choices: [
              { index: 0, message: { role: 'assistant', content: '图中共有 3 个按钮。' }, finish_reason: 'stop' },
            ],
          },
          null,
          2
        ) + '\n<<<trace: 1836544 bytes dropped>>>\n',
      truncated: true,
    },
  ],
}

const scenarios = [
  scenarioSuccess,
  scenarioStream,
  scenarioRetry,
  scenarioUnauthorized,
  scenarioPartial,
  scenarioCancelled,
  scenarioLarge,
]

// ---------------------------------------------------------------------------
// 生成导入文件
// ---------------------------------------------------------------------------

function sqlValue(value) {
  if (value === null || value === undefined) return 'NULL'
  if (typeof value === 'number') return String(value)
  if (typeof value === 'boolean') return value ? 'true' : 'false'
  return `'${String(value).replace(/'/g, "''")}'`
}

function buildSql() {
  const lines = [
    'BEGIN;',
    `DELETE FROM request_trace_events WHERE request_id LIKE '${SEED_PREFIX}%';`,
    `DELETE FROM request_attempts WHERE request_id LIKE '${SEED_PREFIX}%';`,
    `DELETE FROM request_traces WHERE request_id LIKE '${SEED_PREFIX}%';`,
  ]

  for (const scenario of scenarios) {
    const trace = scenario.trace
    // 表列名是 group_name：GROUP 是 SQL 关键字，模型里做了重命名。
    const columns = Object.keys(trace).map((column) =>
      column === 'group' ? 'group_name' : column
    )
    lines.push(
      `INSERT INTO request_traces (${columns.join(', ')}) VALUES (${columns
        .map((column) => sqlValue(trace[column === 'group_name' ? 'group' : column]))
        .join(', ')});`
    )

    for (const attempt of scenario.attempts) {
      const attemptColumns = Object.keys(attempt)
      lines.push(
        `INSERT INTO request_attempts (request_id, ${attemptColumns.join(', ')}) VALUES (${sqlValue(
          trace.request_id
        )}, ${attemptColumns.map((column) => sqlValue(attempt[column])).join(', ')});`
      )
    }

    scenario.events.forEach(([type, attemptNo, data], index) => {
      lines.push(
        `INSERT INTO request_trace_events (request_id, seq, attempt_no, event_type, event_data, occurred_at) VALUES (${sqlValue(
          trace.request_id
        )}, ${index + 1}, ${attemptNo}, ${sqlValue(type)}, ${sqlValue(
          data ? JSON.stringify(data) : ''
        )}, ${trace.started_at + index * 12});`
      )
    })
  }

  lines.push('COMMIT;')
  return lines.join('\n') + '\n'
}

function buildPayloadRows() {
  const rows = []
  for (const scenario of scenarios) {
    for (const payload of scenario.payloads) {
      const body = payload.body || ''
      rows.push({
        request_id: scenario.trace.request_id,
        attempt_no: payload.attempt_no,
        payload_type: payload.payload_type,
        // 占位符换成真实 request_id：客户端响应头里确实会带这个值。
        headers: payload.headers.replaceAll('placeholder', scenario.trace.request_id),
        body,
        content_type: payload.content_type,
        body_size: Buffer.byteLength(body, 'utf8'),
        body_sha256: createHash('sha256').update(body).digest('hex'),
        truncated: payload.truncated ? 1 : 0,
        created_at: scenario.trace.created_at,
      })
    }
  }
  return rows
}

function run(command, args, input) {
  execFileSync(command, args, {
    input,
    stdio: ['pipe', 'pipe', 'pipe'],
    maxBuffer: 64 * 1024 * 1024,
  })
}

const tempDir = fs.mkdtempSync(path.join(os.tmpdir(), 'trace-seed-'))
const sqlPath = path.join(tempDir, 'seed.sql')
const jsonlPath = path.join(tempDir, 'payloads.jsonl')

fs.writeFileSync(sqlPath, buildSql(), 'utf8')
const payloadRows = buildPayloadRows()
fs.writeFileSync(
  jsonlPath,
  payloadRows.map((row) => JSON.stringify(row)).join('\n') + '\n',
  'utf8'
)

console.log(`traces:   ${scenarios.length}`)
console.log(`attempts: ${scenarios.reduce((sum, item) => sum + item.attempts.length, 0)}`)
console.log(`events:   ${scenarios.reduce((sum, item) => sum + item.events.length, 0)}`)
console.log(`payloads: ${payloadRows.length}`)

// 元数据进 PostgreSQL
run('docker', [
  'exec',
  '-i',
  PG_CONTAINER,
  'psql',
  '-v',
  'ON_ERROR_STOP=1',
  '-U',
  PG_USER,
  '-d',
  PG_DATABASE,
  '-q',
  '-f',
  '-',
], fs.readFileSync(sqlPath))

// 报文进 ClickHouse：先清旧数据（mutations_sync 保证同步完成）
run('docker', [
  'exec',
  CH_CONTAINER,
  'clickhouse-client',
  '-u',
  CH_USER,
  `--password=${CH_PASSWORD}`,
  '-d',
  CH_DATABASE,
  '-q',
  `ALTER TABLE request_trace_payloads DELETE WHERE request_id LIKE '${SEED_PREFIX}%' SETTINGS mutations_sync = 1`,
])

run('docker', [
  'exec',
  '-i',
  CH_CONTAINER,
  'clickhouse-client',
  '-u',
  CH_USER,
  `--password=${CH_PASSWORD}`,
  '-d',
  CH_DATABASE,
  '--query',
  'INSERT INTO request_trace_payloads FORMAT JSONEachRow',
], fs.readFileSync(jsonlPath))

fs.rmSync(tempDir, { recursive: true, force: true })
console.log('seeded')
