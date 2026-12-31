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
import { ArrowUpRight, UserRound, Users } from 'lucide-react'
import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'

import {
  StaticDataTable,
  type StaticDataTableColumn,
} from '@/components/data-table'
import { EmptyState } from '@/components/empty-state'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { StatusBadge } from '@/components/status-badge'
import { Button } from '@/components/ui/button'
import { toIntlLocale } from '@/i18n/languages'
import { formatLogQuota, formatNumber } from '@/lib/format'

import type { UsageAttributionSummaryItem } from '../types'

interface EndUserSummaryTableProps {
  items: UsageAttributionSummaryItem[]
  groupByDay: boolean
  isLoading: boolean
  isError: boolean
  sensitiveVisible: boolean
  onRetry: () => void
  onSelectEndUser: (endUserId: string, day?: string) => void
}

export function EndUserSummaryTable(props: EndUserSummaryTableProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const groupByDay = props.groupByDay
  const sensitiveVisible = props.sensitiveVisible
  const onSelectEndUser = props.onSelectEndUser

  const columns = useMemo<
    StaticDataTableColumn<UsageAttributionSummaryItem>[]
  >(() => {
    const cols: StaticDataTableColumn<UsageAttributionSummaryItem>[] = []

    if (groupByDay) {
      cols.push({
        id: 'day',
        header: t('Date'),
        cell: (row) => (
          <span className='font-mono text-xs tabular-nums'>
            {row.day || '-'}
          </span>
        ),
      })
    }

    cols.push(
      {
        id: 'end_user_id',
        header: t('End User ID'),
        cell: (row) => {
          if (!row.end_user_id) {
            return (
              <span className='text-muted-foreground text-xs italic'>
                {t('Unattributed')}
              </span>
            )
          }
          const label = sensitiveVisible ? row.end_user_id : '••••'
          return (
            <StatusBadge
              label={label}
              icon={UserRound}
              copyText={sensitiveVisible ? row.end_user_id : undefined}
              size='sm'
              showDot={false}
              className='border-border/60 bg-muted/30 text-foreground h-6 max-w-[260px] gap-1.5 overflow-hidden rounded-md border px-2 py-0.5 font-mono'
            />
          )
        },
      },
      {
        id: 'request_count',
        header: t('Requests'),
        cell: (row) => (
          <span className='font-mono text-xs font-medium tabular-nums'>
            {formatNumber(row.request_count, locale)}
          </span>
        ),
      },
      {
        id: 'tokens',
        header: t('Tokens', { context: 'usage' }),
        cell: (row) => (
          <div className='flex flex-col gap-0.5'>
            <span className='font-mono text-xs font-medium tabular-nums'>
              {formatNumber(row.input_tokens, locale)} /{' '}
              {formatNumber(row.output_tokens, locale)}
            </span>
            {row.cached_input_tokens > 0 && (
              <span className='text-muted-foreground/60 text-[11px] tabular-nums'>
                {t('Cache')}↓ {formatNumber(row.cached_input_tokens, locale)}
              </span>
            )}
          </div>
        ),
      },
      {
        id: 'quota',
        header: t('Cost'),
        cell: (row) => (
          <span className='font-mono text-xs font-semibold tabular-nums'>
            {sensitiveVisible ? formatLogQuota(row.quota) : '••••'}
          </span>
        ),
      },
      {
        id: 'actions',
        header: '',
        className: 'w-28 text-right',
        cellClassName: 'text-right',
        cell: (row) => {
          if (!row.end_user_id) return null
          return (
            <Button
              type='button'
              variant='ghost'
              size='sm'
              className='h-7 gap-1 px-2 text-xs'
              onClick={() => onSelectEndUser(row.end_user_id, row.day)}
            >
              {t('View Logs')}
              <ArrowUpRight className='size-3.5' aria-hidden='true' />
            </Button>
          )
        },
      }
    )

    return cols
  }, [t, locale, groupByDay, sensitiveVisible, onSelectEndUser])

  if (props.isLoading) {
    return <LoadingState />
  }

  if (props.isError) {
    return <ErrorState onRetry={props.onRetry} />
  }

  if (props.items.length === 0) {
    return (
      <EmptyState
        icon={Users}
        bordered
        title={t('No usage attribution records')}
        description={t(
          'Send X-End-User-ID on model requests to track usage per end user.'
        )}
      />
    )
  }

  return (
    <StaticDataTable
      columns={columns}
      data={props.items}
      getRowKey={(row, idx) => `${row.day ?? 'all'}-${row.end_user_id}-${idx}`}
    />
  )
}
