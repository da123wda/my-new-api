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
import { api } from '@/lib/api'

import type {
  PayloadType,
  TraceDetail,
  TraceListParams,
  TraceListResponse,
  TracePayload,
  TraceStats,
} from './types'

function buildQuery(params: TraceListParams): string {
  const search = new URLSearchParams()
  search.set('p', String(params.p))
  search.set('page_size', String(params.page_size))
  if (params.request_id) search.set('request_id', params.request_id)
  if (params.model) search.set('model', params.model)
  if (params.status) search.set('status', params.status)
  if (params.has_retry !== undefined) {
    search.set('has_retry', String(params.has_retry))
  }
  if (params.start_time) search.set('start_time', String(params.start_time))
  if (params.end_time) search.set('end_time', String(params.end_time))
  return search.toString()
}

export async function listTraces(
  params: TraceListParams
): Promise<TraceListResponse> {
  const res = await api.get(`/api/trace?${buildQuery(params)}`)
  return res.data.data as TraceListResponse
}

export async function getTraceStats(
  params: Partial<TraceListParams>
): Promise<TraceStats> {
  const search = new URLSearchParams()
  if (params.model) search.set('model', params.model)
  if (params.status) search.set('status', params.status)
  if (params.start_time) search.set('start_time', String(params.start_time))
  if (params.end_time) search.set('end_time', String(params.end_time))
  const res = await api.get(`/api/trace/stats?${search.toString()}`)
  return res.data.data as TraceStats
}

export async function getTraceDetail(requestId: string): Promise<TraceDetail> {
  const res = await api.get(
    `/api/trace/${encodeURIComponent(requestId)}`
  )
  return res.data.data as TraceDetail
}

export async function getTracePayload(
  requestId: string,
  attemptNo: number,
  payloadType: PayloadType
): Promise<TracePayload> {
  const search = new URLSearchParams({
    type: payloadType,
    attempt_no: String(attemptNo),
  })
  const res = await api.get(
    `/api/trace/${encodeURIComponent(requestId)}/payload?${search.toString()}`
  )
  return res.data.data as TracePayload
}
