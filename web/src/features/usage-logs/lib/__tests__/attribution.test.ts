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
import { describe, expect, test } from 'vitest'

import { formatLogTagsText, parseLogTags } from '../attribution'

describe('usage log attribution tag parsing', () => {
  test('parses semicolon-delimited request_tags and sorts keys alphabetically', () => {
    expect(
      parseLogTags('workspace=w_19;plan=team;feature=storyboard')
    ).toEqual([
      { key: 'feature', value: 'storyboard' },
      { key: 'plan', value: 'team' },
      { key: 'workspace', value: 'w_19' },
    ])
    expect(
      formatLogTagsText('workspace=w_19;plan=team;feature=storyboard')
    ).toBe('feature=storyboard;plan=team;workspace=w_19')
  })

  test('falls back to other.tags map when request_tags column is empty', () => {
    expect(
      parseLogTags('', { plan: 'pro', feature: 'video:hd' })
    ).toEqual([
      { key: 'feature', value: 'video:hd' },
      { key: 'plan', value: 'pro' },
    ])
  })

  test('ignores malformed segments and empty inputs', () => {
    expect(parseLogTags('')).toEqual([])
    expect(parseLogTags('invalid;;=empty;missingval=;ok=1')).toEqual([
      { key: 'ok', value: '1' },
    ])
  })
})
