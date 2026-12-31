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
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { getRouteApi, useNavigate } from '@tanstack/react-router'
import { Eye, EyeOff } from 'lucide-react'
import { useCallback, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { toIntlLocale } from '@/i18n/languages'
import { formatLogQuota, formatNumber } from '@/lib/format'
import { requireServerSuccess } from '@/lib/server-error-message'
import { cn } from '@/lib/utils'

import { getAllAttributionSummary, getUserAttributionSummary } from '../api'
import { getDefaultTimeRange } from '../lib/utils'
import { CompactDateTimeRangePicker } from './compact-date-time-range-picker'
import { EndUserSummaryTable } from './end-user-summary-table'
import {
  LogsFilterField,
  LogsFilterInput,
  LogsFilterToolbar,
} from './logs-filter-toolbar'
import { useLogsViewScope, useUsageLogsContext } from './usage-logs-provider'

const route = getRouteApi('/_authenticated/usage-logs/$section')

type SummaryGroupMode = 'user_day' | 'user'

interface SummaryFilterDraft {
  sourceKey: string
  startTime: Date
  endTime: Date
  token: string
  endUserId: string
  tag: string
  model: string
  username: string
  channel: string
  groupBy: SummaryGroupMode
}

function SummaryStatBadge(props: {
  label: string
  value: string | number
  accent: string
}) {
  return (
    <span className='border-border/60 bg-muted/25 inline-flex h-7 items-center gap-2 rounded-md border px-2.5 text-xs shadow-xs'>
      <span className={cn('h-3.5 w-0.5 rounded-full', props.accent)} />
      <span className='text-muted-foreground'>{props.label}</span>
      <span className='text-foreground/85 font-mono font-semibold tabular-nums'>
        {props.value}
      </span>
    </span>
  )
}

export function EndUserSummaryView() {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const navigate = useNavigate()
  const queryClient = useQueryClient()
  const searchParams = route.useSearch()
  const { isAdminView: isAdmin } = useLogsViewScope()
  const { sensitiveVisible, setSensitiveVisible } = useUsageLogsContext()

  const searchState = useMemo<SummaryFilterDraft>(() => {
    const defaults = getDefaultTimeRange()
    const groupBy: SummaryGroupMode =
      searchParams.groupBy === 'user' ? 'user' : 'user_day'
    const sourceKey = [
      searchParams.startTime,
      searchParams.endTime,
      searchParams.token,
      searchParams.endUserId,
      searchParams.tag,
      searchParams.model,
      searchParams.username,
      searchParams.channel,
      groupBy,
    ]
      .map((item) => String(item ?? ''))
      .join('\u001f')

    return {
      sourceKey,
      startTime: searchParams.startTime
        ? new Date(searchParams.startTime)
        : defaults.start,
      endTime: searchParams.endTime
        ? new Date(searchParams.endTime)
        : defaults.end,
      token: searchParams.token || '',
      endUserId: searchParams.endUserId || '',
      tag: searchParams.tag || '',
      model: searchParams.model || '',
      username: searchParams.username || '',
      channel: searchParams.channel || '',
      groupBy,
    }
  }, [
    searchParams.startTime,
    searchParams.endTime,
    searchParams.token,
    searchParams.endUserId,
    searchParams.tag,
    searchParams.model,
    searchParams.username,
    searchParams.channel,
    searchParams.groupBy,
  ])

  const [draft, setDraft] = useState<SummaryFilterDraft>(() => searchState)
  const activeDraft =
    draft.sourceKey === searchState.sourceKey ? draft : searchState

  const updateDraft = useCallback(
    (patch: Partial<SummaryFilterDraft>) => {
      setDraft((prev) => {
        const base =
          prev.sourceKey === searchState.sourceKey ? prev : searchState
        return { ...base, ...patch, sourceKey: searchState.sourceKey }
      })
    },
    [searchState]
  )

  const browserTz = useMemo(
    () => Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC',
    []
  )

  const apiParams = useMemo(() => {
    const startSec = Math.floor(searchState.startTime.getTime() / 1000)
    const endSec = Math.floor(searchState.endTime.getTime() / 1000)
    return {
      start_timestamp: startSec,
      end_timestamp: endSec,
      ...(searchState.token ? { token_name: searchState.token } : {}),
      ...(searchState.endUserId ? { end_user_id: searchState.endUserId } : {}),
      ...(searchState.tag ? { tag: searchState.tag } : {}),
      ...(searchState.model ? { model_name: searchState.model } : {}),
      ...(isAdmin && searchState.username
        ? { username: searchState.username }
        : {}),
      ...(isAdmin && searchState.channel
        ? { channel: Number(searchState.channel) || 0 }
        : {}),
      group_by:
        searchState.groupBy === 'user' ? 'end_user_id' : 'end_user_id,day',
      tz: browserTz,
    }
  }, [searchState, isAdmin, browserTz])

  const summaryQuery = useQuery({
    queryKey: ['usage-attribution-summary', isAdmin, apiParams],
    queryFn: async () => {
      const response = isAdmin
        ? await getAllAttributionSummary(apiParams)
        : await getUserAttributionSummary(apiParams)
      return requireServerSuccess(response).data
    },
  })

  const handleApply = useCallback(() => {
    void navigate({
      to: '/usage-logs/$section',
      params: { section: 'common' },
      search: {
        view: 'attribution',
        groupBy: activeDraft.groupBy,
        startTime: activeDraft.startTime.getTime(),
        endTime: activeDraft.endTime.getTime(),
        ...(activeDraft.token ? { token: activeDraft.token } : {}),
        ...(activeDraft.endUserId ? { endUserId: activeDraft.endUserId } : {}),
        ...(activeDraft.tag ? { tag: activeDraft.tag } : {}),
        ...(activeDraft.model ? { model: activeDraft.model } : {}),
        ...(isAdmin && activeDraft.username
          ? { username: activeDraft.username }
          : {}),
        ...(isAdmin && activeDraft.channel
          ? { channel: activeDraft.channel }
          : {}),
      },
    })
    void queryClient.invalidateQueries({
      queryKey: ['usage-attribution-summary'],
    })
  }, [activeDraft, isAdmin, navigate, queryClient])

  const handleReset = useCallback(() => {
    const defaults = getDefaultTimeRange()
    void navigate({
      to: '/usage-logs/$section',
      params: { section: 'common' },
      search: {
        view: 'attribution',
        groupBy: 'user_day',
        startTime: defaults.start.getTime(),
        endTime: defaults.end.getTime(),
      },
    })
  }, [navigate])

  const handleSelectEndUser = useCallback(
    (endUserId: string, day?: string) => {
      let startMs = searchState.startTime.getTime()
      let endMs = searchState.endTime.getTime()
      if (day) {
        const parsedStart = new Date(`${day}T00:00:00`)
        const parsedEnd = new Date(`${day}T23:59:59.999`)
        if (!Number.isNaN(parsedStart.getTime())) {
          startMs = parsedStart.getTime()
          endMs = parsedEnd.getTime()
        }
      }
      void navigate({
        to: '/usage-logs/$section',
        params: { section: 'common' },
        search: {
          view: 'logs',
          page: 1,
          startTime: startMs,
          endTime: endMs,
          endUserId,
          ...(searchState.token ? { token: searchState.token } : {}),
          ...(searchState.tag ? { tag: searchState.tag } : {}),
        },
      })
    },
    [navigate, searchState]
  )

  const handleKeyDown = useCallback(
    (e: React.KeyboardEvent) => {
      if (e.key === 'Enter') handleApply()
    },
    [handleApply]
  )

  const totals = summaryQuery.data?.totals
  const totalTokens =
    (totals?.input_tokens ?? 0) + (totals?.output_tokens ?? 0)
  const sensitiveInputClass = sensitiveVisible
    ? undefined
    : '[-webkit-text-security:disc]'

  const hasAdvanced = Boolean(
    activeDraft.model ||
      (isAdmin && activeDraft.username) ||
      (isAdmin && activeDraft.channel)
  )
  const advancedCount = [
    activeDraft.model,
    isAdmin ? activeDraft.username : '',
    isAdmin ? activeDraft.channel : '',
  ].filter(Boolean).length

  const hasActiveFilters = Boolean(
    activeDraft.token ||
      activeDraft.endUserId ||
      activeDraft.tag ||
      hasAdvanced ||
      activeDraft.groupBy !== 'user_day'
  )

  const groupItems = useMemo(
    () => [
      { value: 'user_day', label: t('By End User & Day') },
      { value: 'user', label: t('By End User') },
    ],
    [t]
  )

  const dateFilter = (
    <LogsFilterField wide>
      <CompactDateTimeRangePicker
        start={activeDraft.startTime}
        end={activeDraft.endTime}
        onChange={({ start, end }) => {
          if (start && end) {
            updateDraft({ startTime: start, endTime: end })
          }
        }}
      />
    </LogsFilterField>
  )

  return (
    <div className='flex h-full min-h-0 flex-col gap-3'>
      <LogsFilterToolbar
        compactMobile
        hasActiveFilters={hasActiveFilters}
        hasAdvancedActiveFilters={hasAdvanced}
        advancedFilterCount={advancedCount}
        searchLoading={summaryQuery.isFetching}
        onSearch={handleApply}
        onReset={handleReset}
        actionStart={
          <Tooltip>
            <TooltipTrigger
              render={
                <Button
                  variant='ghost'
                  size='icon'
                  onClick={() => setSensitiveVisible(!sensitiveVisible)}
                  aria-label={sensitiveVisible ? t('Hide') : t('Show')}
                  className='text-muted-foreground hover:text-foreground size-7 max-sm:size-11'
                />
              }
            >
              {sensitiveVisible ? <Eye /> : <EyeOff />}
            </TooltipTrigger>
            <TooltipContent>
              {sensitiveVisible ? t('Hide') : t('Show')}
            </TooltipContent>
          </Tooltip>
        }
        stats={
          <div className='flex flex-wrap items-center gap-2'>
            <SummaryStatBadge
              label={t('End Users')}
              value={formatNumber(totals?.end_user_count ?? 0, locale)}
              accent='bg-emerald-500/70'
            />
            <SummaryStatBadge
              label={t('Requests')}
              value={formatNumber(totals?.request_count ?? 0, locale)}
              accent='bg-violet-500/70'
            />
            <SummaryStatBadge
              label={t('Tokens', { context: 'usage' })}
              value={formatNumber(totalTokens, locale)}
              accent='bg-amber-500/70'
            />
            <SummaryStatBadge
              label={t('Usage')}
              value={
                sensitiveVisible
                  ? formatLogQuota(totals?.quota ?? 0)
                  : '••••'
              }
              accent='bg-sky-500/70'
            />
          </div>
        }
        mobilePinnedFilters={dateFilter}
        primaryFilters={
          <>
            {dateFilter}
            <LogsFilterField>
              <LogsFilterInput
                placeholder={t('Token Name')}
                className={sensitiveInputClass}
                value={activeDraft.token}
                onChange={(e) => updateDraft({ token: e.target.value })}
                onKeyDown={handleKeyDown}
              />
            </LogsFilterField>
            <LogsFilterField>
              <LogsFilterInput
                placeholder={t('End User ID')}
                className={sensitiveInputClass}
                value={activeDraft.endUserId}
                onChange={(e) => updateDraft({ endUserId: e.target.value })}
                onKeyDown={handleKeyDown}
              />
            </LogsFilterField>
            <LogsFilterField>
              <LogsFilterInput
                placeholder={t('Request Tag (key:value)')}
                value={activeDraft.tag}
                onChange={(e) => updateDraft({ tag: e.target.value })}
                onKeyDown={handleKeyDown}
              />
            </LogsFilterField>
            <LogsFilterField>
              <Select
                items={groupItems}
                value={activeDraft.groupBy}
                onValueChange={(value) => {
                  const mode: SummaryGroupMode =
                    value === 'user' ? 'user' : 'user_day'
                  updateDraft({ groupBy: mode })
                }}
              >
                <SelectTrigger aria-label={t('Group By')}>
                  <SelectValue>
                    {activeDraft.groupBy === 'user'
                      ? t('By End User')
                      : t('By End User & Day')}
                  </SelectValue>
                </SelectTrigger>
                <SelectContent alignItemWithTrigger={false}>
                  <SelectGroup>
                    {groupItems.map((item) => (
                      <SelectItem key={item.value} value={item.value}>
                        {item.label}
                      </SelectItem>
                    ))}
                  </SelectGroup>
                </SelectContent>
              </Select>
            </LogsFilterField>
          </>
        }
        advancedFilters={
          <>
            <LogsFilterField>
              <LogsFilterInput
                placeholder={t('Model Name')}
                value={activeDraft.model}
                onChange={(e) => updateDraft({ model: e.target.value })}
                onKeyDown={handleKeyDown}
              />
            </LogsFilterField>
            {isAdmin && (
              <LogsFilterField>
                <LogsFilterInput
                  placeholder={t('Username')}
                  className={sensitiveInputClass}
                  value={activeDraft.username}
                  onChange={(e) => updateDraft({ username: e.target.value })}
                  onKeyDown={handleKeyDown}
                />
              </LogsFilterField>
            )}
            {isAdmin && (
              <LogsFilterField>
                <LogsFilterInput
                  placeholder={t('Channel ID')}
                  value={activeDraft.channel}
                  onChange={(e) => updateDraft({ channel: e.target.value })}
                  onKeyDown={handleKeyDown}
                />
              </LogsFilterField>
            )}
          </>
        }
      />

      <div className='min-h-0 flex-1 overflow-auto'>
        <EndUserSummaryTable
          items={summaryQuery.data?.items ?? []}
          groupByDay={searchState.groupBy === 'user_day'}
          isLoading={summaryQuery.isLoading}
          isError={summaryQuery.isError}
          sensitiveVisible={sensitiveVisible}
          onRetry={() => void summaryQuery.refetch()}
          onSelectEndUser={handleSelectEndUser}
        />
      </div>
    </div>
  )
}
