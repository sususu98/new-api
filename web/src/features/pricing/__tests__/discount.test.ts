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
import { describe, expect, it } from 'vitest'

import {
  formatDiscountTenths,
  formatOfficialPrice,
  getDiscountPercentOff,
  getDiscountTier,
  getDisplayDiscount,
  getUndercutOfficialPrices,
  usesTenthsDiscount,
} from '../lib/discount'
import type { PricingModel } from '../types'

function discountedModel(
  ratio: number,
  overrides: Partial<PricingModel> = {}
): PricingModel {
  return {
    id: 1,
    model_name: 'discounted-model',
    quota_type: 0,
    model_ratio: 1,
    completion_ratio: 4,
    enable_groups: ['default'],
    group_ratio: { default: 1 },
    discount_badge_threshold: 0.95,
    official_discount: {
      ratio,
      components: { input: ratio, output: ratio },
      official: { input: 2.5, output: 10 },
      reference_model: 'discounted-model',
    },
    ...overrides,
  }
}

describe('official price discount display', () => {
  it('rounds the Chinese tenths up and the percent off down so the discount is never overstated', () => {
    expect(formatDiscountTenths(0.6)).toBe('6')
    expect(getDiscountPercentOff(0.6)).toBe(40)
    expect(formatDiscountTenths(0.583)).toBe('5.9')
    expect(getDiscountPercentOff(0.583)).toBe(41)
    expect(formatDiscountTenths(0.0001)).toBe('0.1')
  })

  it('applies the selected group ratio to the headline and every component', () => {
    const model = discountedModel(0.4, {
      enable_groups: ['default', 'vip'],
      group_ratio: { default: 1, vip: 1.5 },
    })
    const discount = getDisplayDiscount(model, { selectedGroup: 'vip' })
    expect(discount?.ratio).toBeCloseTo(0.6)
    expect(discount?.groupRatio).toBe(1.5)
    expect(discount?.components.input).toBeCloseTo(0.6)
    expect(discount?.components.output).toBeCloseTo(0.6)
  })

  it('uses the cheapest usable group when no group is selected', () => {
    const model = discountedModel(0.4, {
      enable_groups: ['default', 'cheap'],
      group_ratio: { default: 1, cheap: 0.5 },
    })
    expect(getDisplayDiscount(model)?.ratio).toBeCloseTo(0.2)
  })

  it('applies the recharge rate only while recharge prices are shown', () => {
    const model = discountedModel(0.5)
    const recharge = { priceRate: 5.6, usdExchangeRate: 7 }
    expect(getDisplayDiscount(model, recharge)?.ratio).toBeCloseTo(0.5)
    const discount = getDisplayDiscount(model, {
      ...recharge,
      showRechargePrice: true,
    })
    expect(discount?.ratio).toBeCloseTo(0.4)
    expect(discount?.rechargeFactor).toBeCloseTo(0.8)
  })

  it('hides the badge above the threshold, including when a group ratio raises the price', () => {
    expect(getDisplayDiscount(discountedModel(0.95))?.ratio).toBe(0.95)
    expect(getDisplayDiscount(discountedModel(0.96))).toBeNull()
    const raised = discountedModel(0.8, {
      enable_groups: ['vip'],
      group_ratio: { vip: 1.25 },
    })
    expect(getDisplayDiscount(raised)).toBeNull()
  })

  it('hides a discount under one percent even with a threshold of 100%', () => {
    const model = discountedModel(0.995, { discount_badge_threshold: 1 })
    expect(getDisplayDiscount(model)).toBeNull()
  })

  it('shows nothing when the feature is off or the model has no official price', () => {
    expect(
      getDisplayDiscount(
        discountedModel(0.5, { discount_badge_threshold: undefined })
      )
    ).toBeNull()
    expect(
      getDisplayDiscount(discountedModel(0.5, { official_discount: null }))
    ).toBeNull()
  })

  it('keeps a free model as a zero ratio in the free tier', () => {
    const discount = getDisplayDiscount(discountedModel(0))
    expect(discount?.ratio).toBe(0)
    expect(discount?.tier).toBe('free')
  })

  it('assigns tiers at the 30% and 60% boundaries', () => {
    expect(getDiscountTier(0.3)).toBe('deep')
    expect(getDiscountTier(0.31)).toBe('big')
    expect(getDiscountTier(0.6)).toBe('big')
    expect(getDiscountTier(0.61)).toBe('regular')
  })

  it('uses tenths for both Chinese interfaces and percent off for the others', () => {
    expect(usesTenthsDiscount('zhCN')).toBe(true)
    expect(usesTenthsDiscount('zhTW')).toBe(true)
    for (const language of ['en', 'fr', 'ru', 'ja', 'vi', undefined]) {
      expect(usesTenthsDiscount(language)).toBe(false)
    }
  })

  it('uses an explicit group ratio instead of the selected group', () => {
    const model = discountedModel(0.4, {
      enable_groups: ['default', 'vip'],
      group_ratio: { default: 1, vip: 1.5 },
    })
    const discount = getDisplayDiscount(model, {
      selectedGroup: 'vip',
      groupRatio: 1,
    })
    expect(discount?.ratio).toBeCloseTo(0.4)
  })
})

describe('struck-through official prices', () => {
  function mixedModel(overrides: Partial<PricingModel> = {}): PricingModel {
    return discountedModel(1, {
      official_discount: {
        ratio: 1,
        components: { input: 0.5, output: 1, cache_read: 0.5 },
        official: { input: 2.5, output: 10, cache_read: 0.25 },
        reference_model: 'discounted-model',
      },
      ...overrides,
    })
  }

  it('returns only the official prices of the components the displayed price undercuts', () => {
    expect(getUndercutOfficialPrices(mixedModel(), { groupRatio: 1 })).toEqual({
      input: 2.5,
      cache_read: 0.25,
    })
  })

  it('applies the group ratio and the recharge rate to each component', () => {
    expect(getUndercutOfficialPrices(mixedModel(), { groupRatio: 2 })).toEqual(
      {}
    )
    expect(
      getUndercutOfficialPrices(mixedModel(), {
        groupRatio: 1,
        showRechargePrice: true,
        priceRate: 3.5,
        usdExchangeRate: 7,
      })
    ).toEqual({ input: 2.5, output: 10, cache_read: 0.25 })
  })

  it('returns nothing while the feature is off', () => {
    const model = mixedModel({ discount_badge_threshold: undefined })
    expect(getUndercutOfficialPrices(model, { groupRatio: 1 })).toEqual({})
  })

  it('formats token prices per token unit and the request price per call', () => {
    expect(formatOfficialPrice(2.5, 'input', 'M')).toBe('$2.5')
    expect(formatOfficialPrice(2.5, 'input', 'K')).toBe('$0.0025')
    expect(formatOfficialPrice(0.04, 'request', 'K')).toBe('$0.04')
  })
})
