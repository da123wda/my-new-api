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
import { useCallback, useEffect, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { SectionPageLayout } from '@/components/layout'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Skeleton } from '@/components/ui/skeleton'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'

import { getTraceStats, listTraces } from './api'
import { TraceDetailSheet } from './components/trace-detail-sheet'
import {
  STATUS_VARIANT,
  formatDuration,
  formatTimestamp,
  shortId,
} from './lib/format'
import type { RequestTrace, TraceStats } from './types'

const PAGE_SIZE = 20

const STATUS_OPTIONS = [
  { value: 'all', label: 'All statuses' },
  { value: 'success', label: 'Success' },
  { value: 'failed', label: 'Failed' },
  { value: 'partial', label: 'Partial' },
  { value: 'cancelled', label: 'Cancelled' },
]

export function RequestTracePage() {
  const { t } = useTranslation()
  const [traces, setTraces] = useState<RequestTrace[]>([])
  const [total, setTotal] = useState(0)
  const [page, setPage] = useState(1)
  const [loading, setLoading] = useState(false)
  const [stats, setStats] = useState<TraceStats | null>(null)
  const [requestId, setRequestId] = useState('')
  const [model, setModel] = useState('')
  const [status, setStatus] = useState('all')
  const [hasRetry, setHasRetry] = useState(false)
  const [activeRequestId, setActiveRequestId] = useState('')
  const [detailOpen, setDetailOpen] = useState(false)

  const query = useMemo(
    () => ({
      p: page,
      page_size: PAGE_SIZE,
      request_id: requestId.trim() || undefined,
      model: model.trim() || undefined,
      status: status === 'all' ? undefined : status,
      has_retry: hasRetry ? true : undefined,
    }),
    [page, requestId, model, status, hasRetry]
  )

  const load = useCallback(async () => {
    setLoading(true)
    try {
      const [list, statsData] = await Promise.all([
        listTraces(query),
        getTraceStats(query),
      ])
      setTraces(list.items ?? [])
      setTotal(list.total ?? 0)
      setStats(statsData)
    } catch {
      setTraces([])
      setTotal(0)
    } finally {
      setLoading(false)
    }
  }, [query])

  useEffect(() => {
    void load()
  }, [load])

  const openDetail = (id: string) => {
    setActiveRequestId(id)
    setDetailOpen(true)
  }

  const totalPages = Math.max(1, Math.ceil(total / PAGE_SIZE))

  return (
    <SectionPageLayout>
      <SectionPageLayout.Title>{t('Request traces')}</SectionPageLayout.Title>
      <SectionPageLayout.Actions>
        <Button variant='outline' size='sm' onClick={() => void load()}>
          {t('Refresh')}
        </Button>
      </SectionPageLayout.Actions>
      <SectionPageLayout.Content>
        <div className='flex flex-col gap-3'>
          <div className='grid gap-3 sm:grid-cols-4'>
            {[
              { label: t('Total requests'), value: stats?.total ?? 0 },
              { label: t('Failed'), value: stats?.failed ?? 0 },
              { label: t('Retried'), value: stats?.retried ?? 0 },
              {
                label: t('Avg latency'),
                value: formatDuration(stats?.avg_cost_ms ?? 0),
              },
            ].map((item) => (
              <Card key={item.label}>
                <CardContent className='p-3'>
                  <div className='text-muted-foreground text-xs'>{item.label}</div>
                  <div className='text-xl font-semibold'>{item.value}</div>
                </CardContent>
              </Card>
            ))}
          </div>

          <div className='flex flex-wrap items-end gap-2'>
            <Input
              className='w-56'
              placeholder={t('Request ID')}
              value={requestId}
              onChange={(event) => {
                setPage(1)
                setRequestId(event.target.value)
              }}
            />
            <Input
              className='w-44'
              placeholder={t('Model')}
              value={model}
              onChange={(event) => {
                setPage(1)
                setModel(event.target.value)
              }}
            />
            <Select
              value={status}
              onValueChange={(value) => {
                setPage(1)
                setStatus(value ?? 'all')
              }}
            >
              <SelectTrigger className='w-40'>
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {STATUS_OPTIONS.map((option) => (
                  <SelectItem key={option.value} value={option.value}>
                    {t(option.label)}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
            <Button
              variant={hasRetry ? 'default' : 'outline'}
              size='sm'
              onClick={() => {
                setPage(1)
                setHasRetry((value) => !value)
              }}
            >
              {t('Retried only')}
            </Button>
          </div>

          <div className='rounded-md border'>
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead className='w-40'>{t('Time')}</TableHead>
                  <TableHead>{t('Request ID')}</TableHead>
                  <TableHead className='w-28'>{t('User')}</TableHead>
                  <TableHead className='w-40'>{t('Model')}</TableHead>
                  <TableHead className='w-24'>{t('Status')}</TableHead>
                  <TableHead className='w-20'>{t('HTTP')}</TableHead>
                  <TableHead className='w-24'>{t('Latency')}</TableHead>
                  <TableHead className='w-20'>{t('Attempts')}</TableHead>
                  <TableHead className='w-32'>{t('Channel chain')}</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {loading &&
                  Array.from({ length: 5 }).map((_, index) => (
                    <TableRow key={`skeleton-${index}`}>
                      <TableCell colSpan={9}>
                        <Skeleton className='h-6 w-full' />
                      </TableCell>
                    </TableRow>
                  ))}
                {!loading && traces.length === 0 && (
                  <TableRow>
                    <TableCell
                      colSpan={9}
                      className='text-muted-foreground py-10 text-center text-sm'
                    >
                      {t('No trace records yet')}
                    </TableCell>
                  </TableRow>
                )}
                {!loading &&
                  traces.map((trace) => (
                    <TableRow
                      key={trace.request_id}
                      className='cursor-pointer'
                      onClick={() => openDetail(trace.request_id)}
                    >
                      <TableCell className='text-xs'>
                        {formatTimestamp(trace.created_at)}
                      </TableCell>
                      <TableCell className='font-mono text-xs'>
                        {shortId(trace.request_id)}
                      </TableCell>
                      <TableCell className='text-xs'>
                        {trace.username || trace.user_id}
                      </TableCell>
                      <TableCell className='text-xs'>
                        {trace.model_name || '-'}
                        {trace.is_stream && (
                          <Badge variant='outline' className='ml-1'>
                            SSE
                          </Badge>
                        )}
                      </TableCell>
                      <TableCell>
                        <Badge variant={STATUS_VARIANT[trace.status]}>
                          {trace.status}
                        </Badge>
                      </TableCell>
                      <TableCell className='text-xs'>{trace.http_status}</TableCell>
                      <TableCell className='text-xs'>
                        {formatDuration(trace.duration_ms)}
                      </TableCell>
                      <TableCell className='text-xs'>
                        {trace.attempt_count > 1 ? (
                          <Badge variant='warning'>{trace.attempt_count}</Badge>
                        ) : (
                          trace.attempt_count
                        )}
                      </TableCell>
                      <TableCell className='text-muted-foreground text-xs'>
                        {trace.used_channels || '-'}
                      </TableCell>
                    </TableRow>
                  ))}
              </TableBody>
            </Table>
          </div>

          <div className='flex items-center justify-between'>
            <span className='text-muted-foreground text-xs'>
              {t('Page {{page}} of {{total}}', {
                page,
                total: totalPages,
              })}
            </span>
            <div className='flex gap-2'>
              <Button
                size='sm'
                variant='outline'
                disabled={page <= 1}
                onClick={() => setPage((value) => Math.max(1, value - 1))}
              >
                {t('Previous')}
              </Button>
              <Button
                size='sm'
                variant='outline'
                disabled={page >= totalPages}
                onClick={() => setPage((value) => Math.min(totalPages, value + 1))}
              >
                {t('Next')}
              </Button>
            </div>
          </div>
        </div>

        <TraceDetailSheet
          requestId={activeRequestId}
          open={detailOpen}
          onOpenChange={setDetailOpen}
        />
      </SectionPageLayout.Content>
    </SectionPageLayout>
  )
}
