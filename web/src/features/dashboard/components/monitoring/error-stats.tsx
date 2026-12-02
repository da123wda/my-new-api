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
import { useQuery } from '@tanstack/react-query'
import {
  Activity,
  AlertTriangle,
  Eye,
  Loader2,
  Percent,
  RotateCcw,
  Search,
} from 'lucide-react'
import { useEffect, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { DatePicker } from '@/components/date-picker'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { getErrorStatsDetail, getErrorStatsSummary } from '@/features/dashboard/api'
import { PanelWrapper } from '@/features/dashboard/components/ui/panel-wrapper'
import { StatCard } from '@/features/dashboard/components/ui/stat-card'
import dayjs from '@/lib/dayjs'
import { formatNumber, formatPercent } from '@/lib/format'
import { requireServerSuccess } from '@/lib/server-error-message'
import type {
  ErrorStatsByModel,
  ErrorStatsByStatus,
  ErrorStatsByUser,
  ErrorStatsDimension,
} from '@/features/dashboard/types'

interface ErrorStatsQueryParams {
  start_timestamp: number
  end_timestamp: number
  status_codes?: string
  user_id?: number
  model_name?: string
  dimension: ErrorStatsDimension
}

interface DetailFilter {
  start_timestamp: number
  end_timestamp: number
  status_codes?: string
  user_id?: number
  model_name?: string
}

interface DraftFilter {
  start: Date | undefined
  end: Date | undefined
  statusCodes: string
  userId: string
  modelName: string
}

function startOfDay(date: Date) {
  return new Date(date.getFullYear(), date.getMonth(), date.getDate())
}

function endOfDay(date: Date) {
  return new Date(date.getFullYear(), date.getMonth(), date.getDate(), 23, 59, 59)
}

function defaultStart() {
  const date = new Date()
  date.setDate(date.getDate() - 7)
  return startOfDay(date)
}

const DEFAULT_DRAFT: DraftFilter = {
  start: defaultStart(),
  end: endOfDay(new Date()),
  statusCodes: '',
  userId: '',
  modelName: '',
}

const DIMENSION_OPTIONS: { value: ErrorStatsDimension; labelKey: string }[] = [
  { value: 'status', labelKey: 'By Status Code' },
  { value: 'model', labelKey: 'By Model' },
  { value: 'user', labelKey: 'By User' },
]

function buildQuery(
  draft: DraftFilter,
  dimension: ErrorStatsDimension
): ErrorStatsQueryParams {
  const userId = Number(draft.userId)
  return {
    start_timestamp: draft.start
      ? Math.floor(draft.start.getTime() / 1000)
      : 0,
    end_timestamp: draft.end ? Math.floor(draft.end.getTime() / 1000) : 0,
    status_codes: draft.statusCodes || undefined,
    user_id: Number.isInteger(userId) && userId > 0 ? userId : undefined,
    model_name: draft.modelName || undefined,
    dimension,
  }
}

interface RowDelta {
  status_codes?: string
  user_id?: number
  model_name?: string
}

function ErrorStatsTable(props: {
  dimension: ErrorStatsDimension
  rows: ErrorStatsByStatus[] | ErrorStatsByModel[] | ErrorStatsByUser[]
  onViewDetail: (delta: RowDelta) => void
}) {
  const { t } = useTranslation()

  const detailButton = (delta: RowDelta) => (
    <Button
      variant='ghost'
      size='sm'
      onClick={() => props.onViewDetail(delta)}
    >
      <Eye className='size-4' />
      {t('View Details')}
    </Button>
  )

  if (props.dimension === 'status') {
    const rows = props.rows as ErrorStatsByStatus[]
    return (
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead>{t('Status Code')}</TableHead>
            <TableHead className='text-right'>{t('Errors')}</TableHead>
            <TableHead className='text-right'>{t('Actions')}</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {rows.map((row) => (
            <TableRow key={row.http_status}>
              <TableCell>{row.http_status}</TableCell>
              <TableCell className='text-right'>
                {formatNumber(row.count)}
              </TableCell>
              <TableCell className='text-right'>
                {detailButton({ status_codes: String(row.http_status) })}
              </TableCell>
            </TableRow>
          ))}
        </TableBody>
      </Table>
    )
  }

  if (props.dimension === 'model') {
    const rows = props.rows as ErrorStatsByModel[]
    return (
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead>{t('Model')}</TableHead>
            <TableHead className='text-right'>{t('Requests')}</TableHead>
            <TableHead className='text-right'>{t('Errors')}</TableHead>
            <TableHead className='text-right'>{t('Error Rate')}</TableHead>
            <TableHead className='text-right'>{t('Actions')}</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {rows.map((row) => (
            <TableRow key={row.model_name}>
              <TableCell>{row.model_name || '-'}</TableCell>
              <TableCell className='text-right'>
                {formatNumber(row.total)}
              </TableCell>
              <TableCell className='text-right'>
                {formatNumber(row.errors)}
              </TableCell>
              <TableCell className='text-right'>
                {formatPercent(row.error_rate * 100)}
              </TableCell>
              <TableCell className='text-right'>
                {detailButton({ model_name: row.model_name })}
              </TableCell>
            </TableRow>
          ))}
        </TableBody>
      </Table>
    )
  }

  const rows = props.rows as ErrorStatsByUser[]
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>{t('User')}</TableHead>
          <TableHead className='text-right'>{t('Requests')}</TableHead>
          <TableHead className='text-right'>{t('Errors')}</TableHead>
          <TableHead className='text-right'>{t('Error Rate')}</TableHead>
          <TableHead className='text-right'>{t('Actions')}</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {rows.map((row) => (
          <TableRow key={row.user_id}>
            <TableCell>{row.username || row.user_id}</TableCell>
            <TableCell className='text-right'>
              {formatNumber(row.total)}
            </TableCell>
            <TableCell className='text-right'>
              {formatNumber(row.errors)}
            </TableCell>
            <TableCell className='text-right'>
              {formatPercent(row.error_rate * 100)}
            </TableCell>
            <TableCell className='text-right'>
              {detailButton({ user_id: row.user_id })}
            </TableCell>
          </TableRow>
        ))}
      </TableBody>
    </Table>
  )
}

function ErrorStatsDetailDialog(props: {
  filter: DetailFilter | null
  onClose: () => void
}) {
  const { t } = useTranslation()
  const [page, setPage] = useState(1)
  const pageSize = 20

  useEffect(() => {
    setPage(1)
  }, [props.filter])

  const { data, isLoading } = useQuery({
    queryKey: ['dashboard', 'error-stats-detail', props.filter, page],
    queryFn: async () =>
      requireServerSuccess(
        await getErrorStatsDetail({ ...props.filter!, page, page_size: pageSize })
      ),
    select: (res) => (res.success ? res.data : null),
    enabled: props.filter != null,
  })

  const items = data?.items ?? []
  const total = data?.total ?? 0
  const totalPages = Math.max(1, Math.ceil(total / pageSize))

  return (
    <Dialog open={props.filter != null} onOpenChange={(open) => !open && props.onClose()}>
      <DialogContent className='sm:max-w-6xl'>
        <DialogHeader>
          <DialogTitle>{t('Error Details')}</DialogTitle>
          <DialogDescription>
            {t('Total {{count}} records', { count: total })}
          </DialogDescription>
        </DialogHeader>

        <div className='max-h-[80vh] overflow-auto'>
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>{t('Request ID')}</TableHead>
                <TableHead>{t('Time')}</TableHead>
                <TableHead>{t('User')}</TableHead>
                <TableHead>{t('Model')}</TableHead>
                <TableHead>{t('Status Code')}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {isLoading ? (
                <TableRow>
                  <TableCell colSpan={5} className='py-6 text-center'>
                    <Loader2 className='text-muted-foreground mx-auto size-5 animate-spin' />
                  </TableCell>
                </TableRow>
              ) : (
                items.map((row) => (
                  <TableRow key={row.request_id}>
                    <TableCell className='max-w-[200px] truncate' title={row.request_id}>
                      {row.request_id}
                    </TableCell>
                    <TableCell>
                      {dayjs(row.bucket_ts).format('YYYY-MM-DD HH:mm')}
                    </TableCell>
                    <TableCell>{row.username || row.user_id}</TableCell>
                    <TableCell>{row.model_name || '-'}</TableCell>
                    <TableCell>{row.http_status}</TableCell>
                  </TableRow>
                ))
              )}
            </TableBody>
          </Table>
        </div>

        <DialogFooter>
          <div className='flex items-center gap-2'>
            <Button
              variant='outline'
              size='sm'
              disabled={page <= 1}
              onClick={() => setPage((prev) => prev - 1)}
            >
              {t('Previous')}
            </Button>
            <span className='text-muted-foreground text-sm tabular-nums'>
              {page} / {totalPages}
            </span>
            <Button
              variant='outline'
              size='sm'
              disabled={page >= totalPages}
              onClick={() => setPage((prev) => prev + 1)}
            >
              {t('Next')}
            </Button>
          </div>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

export function ErrorStats() {
  const { t } = useTranslation()
  const [draft, setDraft] = useState<DraftFilter>(DEFAULT_DRAFT)
  const [dimension, setDimension] = useState<ErrorStatsDimension>('status')
  const [applied, setApplied] = useState<ErrorStatsQueryParams>(() =>
    buildQuery(DEFAULT_DRAFT, 'status')
  )
  const [detailFilter, setDetailFilter] = useState<DetailFilter | null>(null)

  const { data, isLoading, isFetching } = useQuery({
    queryKey: ['dashboard', 'error-stats', applied],
    queryFn: async () =>
      requireServerSuccess(await getErrorStatsSummary(applied)),
    select: (res) => (res.success ? res.data : null),
    staleTime: 30_000,
  })

  const summary = data ?? null
  const rows = useMemo(() => summary?.rows ?? [], [summary])
  const hasData = !isLoading && summary != null && summary.total_requests > 0
  const activeLabel =
    DIMENSION_OPTIONS.find((option) => option.value === dimension)?.labelKey ??
    'By Status Code'

  const handleApply = () => {
    setApplied(buildQuery(draft, dimension))
  }

  const handleReset = () => {
    setDraft(DEFAULT_DRAFT)
    setDimension('status')
    setApplied(buildQuery(DEFAULT_DRAFT, 'status'))
  }

  const handleDimensionChange = (value: ErrorStatsDimension) => {
    setDimension(value)
    setApplied((prev) => ({ ...prev, dimension: value }))
  }

  const handleViewDetail = (delta: RowDelta) => {
    setDetailFilter({
      start_timestamp: applied.start_timestamp,
      end_timestamp: applied.end_timestamp,
      status_codes: delta.status_codes,
      user_id: delta.user_id,
      model_name: delta.model_name,
    })
  }

  return (
    <div className='space-y-3'>
      <div className='grid gap-2 rounded-2xl border bg-card p-3 shadow-xs sm:p-4'>
        <div className='grid gap-3 lg:grid-cols-4'>
          <div className='grid gap-1.5'>
            <Label>{t('Start Time')}</Label>
            <DatePicker
              selected={draft.start}
              onSelect={(date) =>
                setDraft((prev) => ({ ...prev, start: date }))
              }
              placeholder={t('Select start time')}
            />
          </div>
          <div className='grid gap-1.5'>
            <Label>{t('End Time')}</Label>
            <DatePicker
              selected={draft.end}
              onSelect={(date) =>
                setDraft((prev) => ({ ...prev, end: date }))
              }
              placeholder={t('Select end time')}
            />
          </div>
          <div className='grid gap-1.5'>
            <Label>{t('Status Codes')}</Label>
            <Input
              value={draft.statusCodes}
              onChange={(e) =>
                setDraft((prev) => ({ ...prev, statusCodes: e.target.value }))
              }
              placeholder='400, 429, 502'
            />
          </div>
          <div className='grid gap-1.5'>
            <Label>{t('User ID')}</Label>
            <Input
              value={draft.userId}
              onChange={(e) =>
                setDraft((prev) => ({ ...prev, userId: e.target.value }))
              }
              placeholder={t('Filter by user id')}
            />
          </div>
          <div className='grid gap-1.5'>
            <Label>{t('Model Name')}</Label>
            <Input
              value={draft.modelName}
              onChange={(e) =>
                setDraft((prev) => ({ ...prev, modelName: e.target.value }))
              }
              placeholder={t('Filter by model name')}
            />
          </div>
          <div className='flex items-end gap-2 lg:col-span-3'>
            <Button onClick={handleApply}>
              {isFetching ? (
                <Loader2 className='size-4 animate-spin' />
              ) : (
                <Search className='size-4' />
              )}
              {t('Search')}
            </Button>
            <Button variant='outline' onClick={handleReset}>
              <RotateCcw className='size-4' />
              {t('Reset')}
            </Button>
          </div>
        </div>
      </div>

      <div className='flex items-center gap-1.5 overflow-x-auto pb-1'>
        <Tabs
          value={dimension}
          onValueChange={(value) =>
            handleDimensionChange(value as ErrorStatsDimension)
          }
        >
          <TabsList>
            {DIMENSION_OPTIONS.map((option) => (
              <TabsTrigger key={option.value} value={option.value}>
                {t(option.labelKey)}
              </TabsTrigger>
            ))}
          </TabsList>
        </Tabs>
      </div>

      <div className='grid gap-3 sm:grid-cols-3'>
        <StatCard
          title={t('Total Requests')}
          value={formatNumber(summary?.total_requests ?? 0)}
          description=''
          icon={Activity}
          tone='accent-1'
          loading={isLoading}
        />
        <StatCard
          title={t('Total Errors')}
          value={formatNumber(summary?.total_errors ?? 0)}
          description=''
          icon={AlertTriangle}
          tone='accent-2'
          loading={isLoading}
        />
        <StatCard
          title={t('Error Rate')}
          value={formatPercent((summary?.error_rate ?? 0) * 100)}
          description=''
          icon={Percent}
          tone='accent-3'
          loading={isLoading}
        />
      </div>

      <PanelWrapper
        title={t(activeLabel)}
        loading={isLoading}
        empty={!hasData}
        height='h-auto'
      >
        <ErrorStatsTable
          dimension={dimension}
          rows={rows}
          onViewDetail={handleViewDetail}
        />
      </PanelWrapper>

      <ErrorStatsDetailDialog
        filter={detailFilter}
        onClose={() => setDetailFilter(null)}
      />
    </div>
  )
}
