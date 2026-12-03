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
import { act, render, screen } from '@testing-library/react'
import i18next from 'i18next'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { toIntlLocale } from '@/i18n/languages'

import { ModelDiscountBadge } from '../components/model-discount-badge'
import { formatPromotionTimeLeft, getPromotionTimeLeft } from '../lib/promotion'
import type { PricingModel } from '../types'

const NOW = new Date('2026-12-02T08:00:00Z').getTime()
const MINUTE = 60
const HOUR = 60 * MINUTE
const DAY = 24 * HOUR

function offerEndingIn(seconds: number) {
  return NOW / 1000 + seconds
}

function discountedModel(overrides: Partial<PricingModel> = {}): PricingModel {
  return {
    id: 1,
    model_name: 'offer-model',
    quota_type: 0,
    model_ratio: 1,
    completion_ratio: 4,
    enable_groups: ['default'],
    group_ratio: { default: 1 },
    discount_badge_threshold: 0.95,
    official_discount: {
      ratio: 0.5,
      components: { input: 0.5, output: 0.5 },
      official: { input: 4, output: 16 },
      reference_model: 'offer-model',
    },
    promotion_ends_at: offerEndingIn(3 * DAY + 5 * HOUR),
    ...overrides,
  }
}

describe('limited-time offer time left', () => {
  it('rounds days and hours down and the last minutes up', () => {
    const left = (seconds: number) =>
      getPromotionTimeLeft(offerEndingIn(seconds), NOW)
    expect(left(3 * DAY + 23 * HOUR)).toEqual({ value: 3, unit: 'day' })
    expect(left(DAY)).toEqual({ value: 1, unit: 'day' })
    expect(left(DAY - 1)).toEqual({ value: 23, unit: 'hour' })
    expect(left(HOUR)).toEqual({ value: 1, unit: 'hour' })
    expect(left(HOUR - 1)).toEqual({ value: 60, unit: 'minute' })
    expect(left(1)).toEqual({ value: 1, unit: 'minute' })
    expect(left(0)).toBeNull()
    expect(left(-MINUTE)).toBeNull()
  })

  it.each([
    ['zhCN', '3天', '5小时', '12分钟'],
    ['zhTW', '3 天', '5 小時', '12 分鐘'],
    ['en', '3 days', '5 hr', '12 min'],
    // French separates the unit with a no-break space.
    ['fr', '3\u202fj', '5\u202fh', '12\u00a0min'],
    ['ru', '3 дн.', '5 ч', '12 мин'],
    ['ja', '3 日', '5 時間', '12 分'],
    ['vi', '3 ngày', '5 giờ', '12 phút'],
  ])(
    'formats the time left in the short units of %s',
    (language, days, hours, minutes) => {
      const locale = toIntlLocale(language)
      expect(formatPromotionTimeLeft({ value: 3, unit: 'day' }, locale)).toBe(
        days
      )
      expect(formatPromotionTimeLeft({ value: 5, unit: 'hour' }, locale)).toBe(
        hours
      )
      expect(
        formatPromotionTimeLeft({ value: 12, unit: 'minute' }, locale)
      ).toBe(minutes)
    }
  )

  it('falls back to the runtime language for an invalid language', () => {
    const timeLeft = { value: 3, unit: 'day' } as const
    expect(
      formatPromotionTimeLeft(timeLeft, toIntlLocale('not a language!'))
    ).toBe(formatPromotionTimeLeft(timeLeft))
  })
})

describe('limited-time offer countdown', () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['Date', 'setTimeout', 'clearTimeout'] })
    vi.setSystemTime(NOW)
  })

  afterEach(async () => {
    vi.useRealTimers()
    await i18next.changeLanguage('en')
  })

  it('switches to hours when less than a day is left', () => {
    render(
      <ModelDiscountBadge
        model={discountedModel({ promotion_ends_at: offerEndingIn(DAY + 2) })}
        showPromotion
      />
    )
    expect(screen.getByText('Limited time · 1 day left')).toBeVisible()

    act(() => vi.advanceTimersByTime(3_000))
    expect(screen.getByText('Limited time · 23 hr left')).toBeVisible()
  })

  it('disappears when the offer ends and keeps the discount badge', () => {
    render(
      <ModelDiscountBadge
        model={discountedModel({ promotion_ends_at: offerEndingIn(61) })}
        showPromotion
      />
    )
    expect(screen.getByText('Limited time · 2 min left')).toBeVisible()

    act(() => vi.advanceTimersByTime(2_000))
    expect(screen.getByText('Limited time · 1 min left')).toBeVisible()

    act(() => vi.advanceTimersByTime(60_000))
    expect(screen.queryByText(/Limited time/)).not.toBeInTheDocument()
    expect(
      screen.getByRole('img', { name: 'Official price discount: 50% off' })
    ).toBeVisible()
  })

  it('shows no countdown without a shown discount badge or where it is not asked for', () => {
    const { rerender } = render(
      <ModelDiscountBadge
        model={discountedModel({ discount_badge_threshold: undefined })}
        showPromotion
      />
    )
    expect(screen.queryByText(/Limited time/)).not.toBeInTheDocument()

    rerender(<ModelDiscountBadge model={discountedModel()} />)
    expect(screen.getByRole('img')).toBeVisible()
    expect(screen.queryByText(/Limited time/)).not.toBeInTheDocument()
  })

  it('formats the time left in the new language after a language switch', async () => {
    render(<ModelDiscountBadge model={discountedModel()} showPromotion />)
    expect(screen.getByText('Limited time · 3 days left')).toBeVisible()

    await act(() => i18next.changeLanguage('zhCN'))
    expect(screen.getByText('Limited time · 3天 left')).toBeVisible()
  })
})
