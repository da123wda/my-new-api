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
import { toast } from 'sonner'

import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { ScrollArea } from '@/components/ui/scroll-area'
import { Skeleton } from '@/components/ui/skeleton'
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs'

import { getTracePayload } from '../api'
import type { TracePayload, TracePayloadMeta } from '../types'

interface PayloadViewerProps {
  requestId: string
  meta: TracePayloadMeta
}

function formatBytes(bytes: number): string {
  if (!bytes) return '0 B'
  const units = ['B', 'KB', 'MB', 'GB']
  let value = bytes
  let index = 0
  while (value >= 1024 && index < units.length - 1) {
    value /= 1024
    index += 1
  }
  return `${value.toFixed(value >= 10 || index === 0 ? 0 : 1)} ${units[index]}`
}

function prettyJSON(raw: string): string {
  try {
    return JSON.stringify(JSON.parse(raw), null, 2)
  } catch {
    return raw
  }
}

export function PayloadViewer({ requestId, meta }: PayloadViewerProps) {
  const { t } = useTranslation()
  const [payload, setPayload] = useState<TracePayload | null>(null)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  const [mode, setMode] = useState<'pretty' | 'raw'>('pretty')

  useEffect(() => {
    let cancelled = false
    setLoading(true)
    setError('')
    getTracePayload(requestId, meta.attempt_no, meta.payload_type)
      .then((data) => {
        if (!cancelled) setPayload(data)
      })
      .catch((err: unknown) => {
        if (!cancelled) {
          setError(err instanceof Error ? err.message : String(err))
        }
      })
      .finally(() => {
        if (!cancelled) setLoading(false)
      })
    return () => {
      cancelled = true
    }
  }, [requestId, meta.attempt_no, meta.payload_type])

  const body = payload?.body ?? ''
  const isJSON = useMemo(() => {
    if (!body) return false
    const trimmed = body.trim()
    if (!trimmed.startsWith('{') && !trimmed.startsWith('[')) return false
    try {
      JSON.parse(trimmed)
      return true
    } catch {
      return false
    }
  }, [body])

  const headers = useMemo(() => {
    if (!payload?.headers) return [] as [string, string][]
    try {
      return JSON.parse(payload.headers) as [string, string][]
    } catch {
      return [] as [string, string][]
    }
  }, [payload?.headers])

  const handleCopy = async () => {
    try {
      await navigator.clipboard.writeText(body)
      toast.success(t('Copied'))
    } catch {
      toast.error(t('Copy failed'))
    }
  }

  const handleDownload = () => {
    const blob = new Blob([body], { type: 'text/plain;charset=utf-8' })
    const url = URL.createObjectURL(blob)
    const link = document.createElement('a')
    link.href = url
    link.download = `${requestId}-${meta.payload_type}-${meta.attempt_no}.txt`
    link.click()
    URL.revokeObjectURL(url)
  }

  if (loading) {
    return (
      <div className='space-y-2'>
        <Skeleton className='h-6 w-40' />
        <Skeleton className='h-64 w-full' />
      </div>
    )
  }

  if (error) {
    return (
      <div className='text-destructive rounded-md border border-dashed p-4 text-sm'>
        {t('Payload unavailable')}: {error}
      </div>
    )
  }

  return (
    <div className='space-y-3'>
      <div className='text-muted-foreground flex flex-wrap items-center gap-2 text-xs'>
        <Badge variant='outline'>{meta.content_type || 'unknown'}</Badge>
        <span>{formatBytes(meta.body_size)}</span>
        {meta.truncated && <Badge variant='warning'>{t('Truncated')}</Badge>}
        <span className='font-mono'>sha256:{meta.body_sha256.slice(0, 16)}</span>
        <div className='ml-auto flex items-center gap-2'>
          {isJSON && (
            <Tabs
              value={mode}
              onValueChange={(value) => setMode(value as 'pretty' | 'raw')}
            >
              <TabsList>
                <TabsTrigger value='pretty'>{t('Formatted')}</TabsTrigger>
                <TabsTrigger value='raw'>{t('Raw')}</TabsTrigger>
              </TabsList>
            </Tabs>
          )}
          <Button size='sm' variant='outline' onClick={handleCopy}>
            {t('Copy')}
          </Button>
          <Button size='sm' variant='outline' onClick={handleDownload}>
            {t('Download')}
          </Button>
        </div>
      </div>

      {headers.length > 0 && (
        <div className='bg-muted/40 rounded-md border p-2'>
          <div className='text-muted-foreground mb-1 text-xs font-medium'>
            {t('Headers')}
          </div>
          <div className='grid gap-1 font-mono text-xs'>
            {headers.map(([name, value]) => (
              <div key={name} className='flex gap-2'>
                <span className='text-muted-foreground shrink-0'>{name}:</span>
                <span className='break-all'>{value}</span>
              </div>
            ))}
          </div>
        </div>
      )}

      <ScrollArea className='h-[45vh] rounded-md border'>
        <pre className='p-3 font-mono text-xs leading-relaxed break-all whitespace-pre-wrap'>
          {mode === 'pretty' && isJSON ? prettyJSON(body) : body || t('Empty body')}
        </pre>
      </ScrollArea>
    </div>
  )
}
