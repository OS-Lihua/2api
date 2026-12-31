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
export interface AttributionTagItem {
  key: string
  value: string
}

/**
 * Parse canonical "k1=v1;k2=v2" request_tags or fallback other.tags map into
 * sorted key-value pairs for table badges, details dialogs, and CSV exports.
 */
export function parseLogTags(
  requestTags?: string,
  otherTags?: Record<string, string>
): AttributionTagItem[] {
  const map = new Map<string, string>()

  if (requestTags) {
    for (const part of requestTags.split(';')) {
      const trimmed = part.trim()
      if (!trimmed) continue
      const eqIndex = trimmed.indexOf('=')
      if (eqIndex <= 0 || eqIndex >= trimmed.length - 1) continue
      const key = trimmed.slice(0, eqIndex)
      const value = trimmed.slice(eqIndex + 1)
      map.set(key, value)
    }
  } else if (otherTags) {
    for (const [key, value] of Object.entries(otherTags)) {
      if (key && typeof value === 'string' && value) {
        map.set(key, value)
      }
    }
  }

  return [...map.entries()]
    .sort(([a], [b]) => a.localeCompare(b))
    .map(([key, value]) => ({ key, value }))
}

export function formatLogTagsText(
  requestTags?: string,
  otherTags?: Record<string, string>
): string {
  return parseLogTags(requestTags, otherTags)
    .map((item) => `${item.key}=${item.value}`)
    .join(';')
}
