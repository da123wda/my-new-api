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
import { useEffect, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Badge } from '@/components/ui/badge'
import { ScrollArea } from '@/components/ui/scroll-area'
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetHeader,
  SheetTitle,
} from '@/components/ui/sheet'
import { Skeleton } from '@/components/ui/skeleton'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'

import { getTraceDetail } from '../api'
import {
  STATUS_VARIANT,
  formatBytes,
  formatDuration,
  formatTimestamp,
} from '../lib/format'
import type { RelayAttempt, TraceDetail, TraceEvent } from '../types'
import { PayloadViewer } from './payload-viewer'

interface TraceDetailSheetProps {
  requestId: string
  open: boolean
  onOpenChange: (open: boolean) => void
}

function Field({ label, value }: { label: string; value: React.ReactNode }) {
  return (
    <div className='flex flex-col gap-0.5'>
      <span className='text-muted-foreground text-xs'>{label}</span>
      <span className='text-sm break-all'>{value || '-'}</span>
    </div>
  )
}

function attemptPayloadMeta(detail: TraceDetail, attemptNo: number, type: string) {
  return detail.payloads.find(
    (item) => item.attempt_no === attemptNo && item.payload_type === type
  )
}

function AttemptCard({
  detail,
  attempt,
}: {
  detail: TraceDetail
  attempt: RelayAttempt
}) {
  const { t } = useTranslation()
  const [tab, setTab] = useState('upstream_request')
  const requestMeta = attemptPayloadMeta(
    detail,
    attempt.attempt_no,
    'upstream_request'
  )
  const responseMeta = attemptPayloadMeta(
    detail,
    attempt.attempt_no,
    'upstream_response'
  )

  return (
    <div className='rounded-lg border'>
      <div className='flex flex-wrap items-center gap-2 border-b p-3'>
        <Badge variant='outline'>#{attempt.attempt_no}</Badge>
        <span className='text-sm font-medium'>
          {attempt.channel_name || `channel ${attempt.channel_id}`}
        </span>
        <Badge
          variant={
            attempt.upstream_status >= 200 && attempt.upstream_status < 300
              ? 'secondary'
              : 'destructive'
          }
        >
          {attempt.upstream_status || 'n/a'}
        </Badge>
        {attempt.error_code && (
          <Badge variant='destructive'>{attempt.error_code}</Badge>
        )}
        <span className='text-muted-foreground ml-auto text-xs'>
          {formatDuration(attempt.duration_ms)}
        </span>
      </div>

      <div className='grid gap-2 p-3 sm:grid-cols-2'>
        <Field
          label={t('Upstream URL')}
          value={
            <span className='font-mono text-xs'>{attempt.upstream_url || '-'}</span>
          }
        />
        <Field label={t('Upstream model')} value={attempt.upstream_model} />
        <Field
          label={t('Client bytes range')}
          value={`${formatBytes(attempt.client_bytes_from)} → ${formatBytes(
            attempt.client_bytes_to
          )}`}
        />
        <Field
          label={t('Retry decision')}
          value={
            attempt.decision_action
              ? `${attempt.decision_action} (${attempt.decision_reason || '-'})`
              : '-'
          }
        />
        <Field label={t('Error source')} value={attempt.error_source} />
        <Field
          label={t('Upstream request id')}
          value={
            <span className='font-mono text-xs'>
              {attempt.upstream_request_id || '-'}
            </span>
          }
        />
      </div>

      <Tabs value={tab} onValueChange={setTab} className='px-3 pb-3'>
        <TabsList>
          <TabsTrigger value='upstream_request'>
            {t('Upstream request')}
          </TabsTrigger>
          <TabsTrigger value='upstream_response'>
            {t('Upstream response')}
          </TabsTrigger>
        </TabsList>
        <TabsContent value='upstream_request' className='mt-3'>
          {requestMeta ? (
            <PayloadViewer requestId={detail.trace.request_id} meta={requestMeta} />
          ) : (
            <p className='text-muted-foreground text-sm'>{t('No payload captured')}</p>
          )}
        </TabsContent>
        <TabsContent value='upstream_response' className='mt-3'>
          {responseMeta ? (
            <PayloadViewer
              requestId={detail.trace.request_id}
              meta={responseMeta}
            />
          ) : (
            <p className='text-muted-foreground text-sm'>{t('No payload captured')}</p>
          )}
        </TabsContent>
      </Tabs>
    </div>
  )
}

function EventRow({ event, base }: { event: TraceEvent; base: number }) {
  const offset = event.occurred_at - base
  return (
    <div className='flex gap-3 border-b py-2 last:border-b-0'>
      <span className='text-muted-foreground w-10 shrink-0 font-mono text-xs'>
        #{event.seq}
      </span>
      <span className='text-muted-foreground w-16 shrink-0 font-mono text-xs'>
        +{offset}ms
      </span>
      <Badge variant='outline' className='shrink-0'>
        {event.attempt_no >= 0 ? `attempt ${event.attempt_no}` : 'request'}
      </Badge>
      <span className='shrink-0 text-sm font-medium'>{event.event_type}</span>
      {event.event_data && (
        <span className='text-muted-foreground truncate font-mono text-xs'>
          {event.event_data}
        </span>
      )}
    </div>
  )
}

export function TraceDetailSheet({
  requestId,
  open,
  onOpenChange,
}: TraceDetailSheetProps) {
  const { t } = useTranslation()
  const [detail, setDetail] = useState<TraceDetail | null>(null)
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState('')

  useEffect(() => {
    if (!open || !requestId) return
    let cancelled = false
    setLoading(true)
    setError('')
    getTraceDetail(requestId)
      .then((data) => {
        if (!cancelled) setDetail(data)
      })
      .catch((err: unknown) => {
        if (!cancelled) setError(err instanceof Error ? err.message : String(err))
      })
      .finally(() => {
        if (!cancelled) setLoading(false)
      })
    return () => {
      cancelled = true
    }
  }, [open, requestId])

  const clientRequest = useMemo(
    () => detail?.payloads.find((item) => item.payload_type === 'client_request'),
    [detail]
  )
  const clientResponse = useMemo(
    () => detail?.payloads.find((item) => item.payload_type === 'client_response'),
    [detail]
  )

  return (
    <Sheet open={open} onOpenChange={onOpenChange}>
      <SheetContent className='w-full sm:max-w-4xl'>
        <SheetHeader>
          <SheetTitle>{t('Request trace')}</SheetTitle>
          <SheetDescription className='font-mono text-xs break-all'>
            {requestId}
          </SheetDescription>
        </SheetHeader>

        {loading && (
          <div className='space-y-3 px-4'>
            <Skeleton className='h-24 w-full' />
            <Skeleton className='h-64 w-full' />
          </div>
        )}

        {!loading && error && (
          <div className='text-destructive px-4 text-sm'>{error}</div>
        )}

        {!loading && !error && detail && (
          <Tabs defaultValue='overview' className='flex min-h-0 flex-1 flex-col px-4'>
            <TabsList className='mb-3 flex-wrap'>
              <TabsTrigger value='overview'>{t('Overview')}</TabsTrigger>
              <TabsTrigger value='client_request'>{t('Client request')}</TabsTrigger>
              <TabsTrigger value='upstream'>
                {t('Upstream calls')} ({detail.attempts.length})
              </TabsTrigger>
              <TabsTrigger value='client_response'>{t('Final response')}</TabsTrigger>
              <TabsTrigger value='timeline'>{t('Timeline')}</TabsTrigger>
            </TabsList>

            <TabsContent value='overview' className='min-h-0 flex-1 overflow-auto'>
              <div className='grid gap-3 sm:grid-cols-2'>
                <Field
                  label={t('Status')}
                  value={
                    <Badge variant={STATUS_VARIANT[detail.trace.status]}>
                      {detail.trace.status}
                    </Badge>
                  }
                />
                <Field label={t('HTTP status')} value={detail.trace.http_status} />
                <Field label={t('Model')} value={detail.trace.model_name} />
                <Field
                  label={t('Upstream model')}
                  value={detail.trace.upstream_model}
                />
                <Field label={t('User')} value={detail.trace.username || detail.trace.user_id} />
                <Field label={t('Token')} value={detail.trace.token_name} />
                <Field label={t('Group')} value={detail.trace.group} />
                <Field
                  label={t('Endpoint')}
                  value={
                    <span className='font-mono text-xs'>
                      {detail.trace.request_method} {detail.trace.request_path}
                    </span>
                  }
                />
                <Field label={t('Started at')} value={formatTimestamp(detail.trace.started_at)} />
                <Field label={t('Duration')} value={formatDuration(detail.trace.duration_ms)} />
                <Field label={t('Attempts')} value={detail.trace.attempt_count} />
                <Field label={t('Channel chain')} value={detail.trace.used_channels} />
                <Field label={t('Client IP')} value={detail.trace.client_ip} />
                <Field
                  label={t('Traffic')}
                  value={`${formatBytes(detail.trace.bytes_in)} in / ${formatBytes(
                    detail.trace.bytes_out
                  )} out`}
                />
                <Field label={t('Stream')} value={detail.trace.is_stream ? t('Yes') : t('No')} />
                <Field label={t('Node')} value={detail.trace.node_name} />
                {detail.trace.error_code && (
                  <Field
                    label={t('Error')}
                    value={
                      <span className='text-destructive text-xs'>
                        {detail.trace.error_code}: {detail.trace.error_message}
                      </span>
                    }
                  />
                )}
              </div>
            </TabsContent>

            <TabsContent value='client_request' className='min-h-0 flex-1 overflow-auto'>
              {clientRequest ? (
                <PayloadViewer
                  requestId={detail.trace.request_id}
                  meta={clientRequest}
                />
              ) : (
                <p className='text-muted-foreground text-sm'>{t('No payload captured')}</p>
              )}
            </TabsContent>

            <TabsContent value='upstream' className='min-h-0 flex-1 overflow-auto'>
              {detail.attempts.length === 0 ? (
                <p className='text-muted-foreground text-sm'>
                  {t('No upstream call was made')}
                </p>
              ) : (
                <div className='space-y-3'>
                  {detail.attempts.map((attempt) => (
                    <AttemptCard
                      key={attempt.attempt_no}
                      detail={detail}
                      attempt={attempt}
                    />
                  ))}
                </div>
              )}
            </TabsContent>

            <TabsContent value='client_response' className='min-h-0 flex-1 overflow-auto'>
              {clientResponse ? (
                <PayloadViewer
                  requestId={detail.trace.request_id}
                  meta={clientResponse}
                />
              ) : (
                <p className='text-muted-foreground text-sm'>{t('No payload captured')}</p>
              )}
            </TabsContent>

            <TabsContent value='timeline' className='min-h-0 flex-1 overflow-auto'>
              <ScrollArea className='max-h-[70vh] rounded-md border px-3'>
                {detail.events.map((event) => (
                  <EventRow
                    key={event.seq}
                    event={event}
                    base={detail.trace.started_at}
                  />
                ))}
              </ScrollArea>
            </TabsContent>
          </Tabs>
        )}
      </SheetContent>
    </Sheet>
  )
}
