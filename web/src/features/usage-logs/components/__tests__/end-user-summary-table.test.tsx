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
import { fireEvent, render, screen } from '@testing-library/react'
import { describe, expect, test, vi } from 'vitest'

import type { UsageAttributionSummaryItem } from '../../types'
import { EndUserSummaryTable } from '../end-user-summary-table'

const sampleRows: UsageAttributionSummaryItem[] = [
  {
    day: '2026-12-31',
    end_user_id: 'u_7f3a9c1e',
    request_count: 12,
    input_tokens: 18300,
    cached_input_tokens: 4096,
    output_tokens: 2400,
    quota: 250000,
    cost: { amount: '0.500000', currency: 'USD' },
  },
  {
    day: '2026-12-31',
    end_user_id: '',
    request_count: 2,
    input_tokens: 400,
    cached_input_tokens: 0,
    output_tokens: 100,
    quota: 1000,
    cost: { amount: '0.002000', currency: 'USD' },
  },
]

describe('EndUserSummaryTable', () => {
  test('renders empty guidance when items list is empty', () => {
    render(
      <EndUserSummaryTable
        items={[]}
        groupByDay
        isLoading={false}
        isError={false}
        sensitiveVisible
        onRetry={vi.fn()}
        onSelectEndUser={vi.fn()}
      />
    )

    expect(
      screen.getByText('No usage attribution records')
    ).toBeInTheDocument()
  })

  test('renders attributed and unattributed rows and drills down into logs on click', () => {
    const onSelectEndUser = vi.fn()
    render(
      <EndUserSummaryTable
        items={sampleRows}
        groupByDay
        isLoading={false}
        isError={false}
        sensitiveVisible
        onRetry={vi.fn()}
        onSelectEndUser={onSelectEndUser}
      />
    )

    expect(screen.getByText('u_7f3a9c1e')).toBeInTheDocument()
    expect(screen.getByText('Unattributed')).toBeInTheDocument()

    const viewButtons = screen.getAllByRole('button', { name: /View Logs/i })
    expect(viewButtons).toHaveLength(1)
    fireEvent.click(viewButtons[0])
    expect(onSelectEndUser).toHaveBeenCalledWith('u_7f3a9c1e', '2026-12-31')
  })

  test('masks end_user_id and cost when sensitiveVisible is false', () => {
    render(
      <EndUserSummaryTable
        items={sampleRows}
        groupByDay={false}
        isLoading={false}
        isError={false}
        sensitiveVisible={false}
        onRetry={vi.fn()}
        onSelectEndUser={vi.fn()}
      />
    )

    expect(screen.queryByText('u_7f3a9c1e')).not.toBeInTheDocument()
    expect(screen.queryByText('Date')).not.toBeInTheDocument()
    expect(screen.getAllByText('••••').length).toBeGreaterThanOrEqual(2)
  })
})
