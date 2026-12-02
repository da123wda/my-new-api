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

export type TraceStatus =
  | 'success'
  | 'failed'
  | 'partial'
  | 'cancelled'
  | 'ws_unsupported'

export interface RequestTrace {
  request_id: string
  created_at: number
  started_at: number
  finished_at: number
  duration_ms: number
  user_id: number
  token_id: number
  username: string
  token_name: string
  group: string
  model_name: string
  upstream_model: string
  request_method: string
  request_path: string
  client_ip: string
  is_stream: boolean
  status: TraceStatus
  http_status: number
  attempt_count: number
  used_channels: string
  bytes_in: number
  bytes_out: number
  error_code: string
  error_message: string
  node_name: string
}

export interface RelayAttempt {
  id: number
  request_id: string
  attempt_no: number
  started_at: number
  finished_at: number
  duration_ms: number
  channel_id: number
  channel_name: string
  key_index: number
  upstream_method: string
  upstream_url: string
  upstream_model: string
  upstream_status: number
  upstream_request_id: string
  client_bytes_from: number
  client_bytes_to: number
  error_code: string
  error_source: string
  decision_action: string
  decision_reason: string
}

export interface TraceEvent {
  id: number
  request_id: string
  seq: number
  attempt_no: number
  event_type: string
  event_data: string
  occurred_at: number
}

export type PayloadType =
  | 'client_request'
  | 'upstream_request'
  | 'upstream_response'
  | 'client_response'

export interface TracePayloadMeta {
  request_id: string
  attempt_no: number
  payload_type: PayloadType
  headers: string
  content_type: string
  body_size: number
  body_sha256: string
  truncated: boolean
  created_at: number
}

export interface TraceDetail {
  trace: RequestTrace
  attempts: RelayAttempt[]
  events: TraceEvent[]
  payloads: TracePayloadMeta[]
}

export interface TracePayload {
  request_id: string
  attempt_no: number
  payload_type: PayloadType
  headers: string
  content_type: string
  body: string
  body_size: number
  body_sha256: string
  truncated: boolean
  created_at: number
}

export interface TraceStats {
  total: number
  failed: number
  retried: number
  avg_cost_ms: number
}

export interface TraceListParams {
  p: number
  page_size: number
  request_id?: string
  model?: string
  status?: string
  has_retry?: boolean
  start_time?: number
  end_time?: number
}

export interface TraceListResponse {
  page: number
  page_size: number
  total: number
  items: RequestTrace[]
}
