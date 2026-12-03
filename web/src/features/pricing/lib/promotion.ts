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
const MINUTE_MS = 60_000
const HOUR_MS = 60 * MINUTE_MS
const DAY_MS = 24 * HOUR_MS

export type PromotionTimeLeft = {
  value: number
  unit: 'day' | 'hour' | 'minute'
}

/**
 * Time left in a limited-time offer, in its largest whole unit, or null once
 * it has ended. Days and hours round down so the countdown never promises
 * more time than is left; minutes round up so the last minute still shows.
 */
export function getPromotionTimeLeft(
  endsAt: number,
  now: number
): PromotionTimeLeft | null {
  const remaining = endsAt * 1000 - now
  if (remaining <= 0) return null
  if (remaining >= DAY_MS) {
    return { value: Math.floor(remaining / DAY_MS), unit: 'day' }
  }
  if (remaining >= HOUR_MS) {
    return { value: Math.floor(remaining / HOUR_MS), unit: 'hour' }
  }
  return { value: Math.ceil(remaining / MINUTE_MS), unit: 'minute' }
}

/** Formats the time left with the locale's short unit, e.g. "3 days" or "3天". */
export function formatPromotionTimeLeft(
  timeLeft: PromotionTimeLeft,
  locale?: string
): string {
  return new Intl.NumberFormat(locale, {
    style: 'unit',
    unit: timeLeft.unit,
    unitDisplay: 'short',
  }).format(timeLeft.value)
}
