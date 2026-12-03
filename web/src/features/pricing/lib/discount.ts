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
import { formatBillingCurrencyFromUSD } from '@/lib/currency'

import { TOKEN_UNIT_DIVISORS } from '../constants'
import type { DiscountComponent, PricingModel, TokenUnit } from '../types'
import { getDisplayGroupRatio } from './model-helpers'
import { applyRechargeRate } from './price'

// ----------------------------------------------------------------------------
// Official price discount
// ----------------------------------------------------------------------------

export type DiscountTier = 'free' | 'deep' | 'big' | 'regular'

export type DisplayDiscountOptions = {
  selectedGroup?: string
  /** Group ratio of the displayed price; overrides `selectedGroup`. */
  groupRatio?: number
  showRechargePrice?: boolean
  priceRate?: number
  usdExchangeRate?: number
}

export type DisplayDiscount = {
  /** Displayed price / official price. */
  ratio: number
  tier: DiscountTier
  groupRatio: number
  /** Recharge price multiplier; 1 for the standard price. */
  rechargeFactor: number
  components: Partial<Record<DiscountComponent, number>>
}

// Floating-point slack so that, e.g., 0.6 rounds to 6 rather than 6.1.
const ROUNDING_EPSILON = 1e-6

/**
 * Compare the price a model square entry displays with its official price.
 * The displayed price carries the same group ratio and recharge rate as the
 * price summary, so the badge matches the numbers beside it.
 */
export function getDisplayDiscount(
  model: PricingModel,
  options: DisplayDiscountOptions = {}
): DisplayDiscount | null {
  const discount = model.official_discount
  const threshold = model.discount_badge_threshold
  if (!discount || typeof threshold !== 'number') return null

  const { groupRatio, rechargeFactor } = getDisplayFactors(model, options)
  const factor = groupRatio * rechargeFactor
  const ratio = discount.ratio * factor
  if (!isShownDiscount(ratio, threshold)) return null

  const components: DisplayDiscount['components'] = {}
  for (const [component, value] of Object.entries(discount.components)) {
    if (typeof value === 'number' && Number.isFinite(value)) {
      components[component as DiscountComponent] = value * factor
    }
  }
  return {
    ratio,
    tier: getDiscountTier(ratio),
    groupRatio,
    rechargeFactor,
    components,
  }
}

/**
 * Official prices (USD) of the components a displayed price undercuts, for
 * showing them struck through beside it. Each component follows the badge
 * rules on its own, so a cheaper input still shows when the output is not.
 */
export function getUndercutOfficialPrices(
  model: PricingModel,
  options: DisplayDiscountOptions = {}
): Partial<Record<DiscountComponent, number>> {
  const discount = model.official_discount
  const threshold = model.discount_badge_threshold
  if (!discount || typeof threshold !== 'number') return {}

  const { groupRatio, rechargeFactor } = getDisplayFactors(model, options)
  const factor = groupRatio * rechargeFactor
  const prices: Partial<Record<DiscountComponent, number>> = {}
  for (const [component, ratio] of Object.entries(discount.components)) {
    const official = discount.official[component as DiscountComponent]
    if (
      typeof ratio === 'number' &&
      typeof official === 'number' &&
      isShownDiscount(ratio * factor, threshold)
    ) {
      prices[component as DiscountComponent] = official
    }
  }
  return prices
}

/** The group ratio and recharge rate the displayed price carries. */
function getDisplayFactors(
  model: PricingModel,
  options: DisplayDiscountOptions
): { groupRatio: number; rechargeFactor: number } {
  return {
    groupRatio:
      options.groupRatio ?? getDisplayGroupRatio(model, options.selectedGroup),
    rechargeFactor: applyRechargeRate(
      1,
      options.showRechargePrice ?? false,
      options.priceRate ?? 1,
      options.usdExchangeRate ?? 1
    ),
  }
}

/** A discount is shown when it is at or below the threshold and at least 1%. */
function isShownDiscount(ratio: number, threshold: number): boolean {
  if (!Number.isFinite(ratio) || ratio < 0 || ratio > threshold) return false
  return ratio === 0 || getDiscountPercentOff(ratio) >= 1
}

/**
 * Format an official price (USD) in the display currency: token prices per
 * token unit, the request price per call. The unit label is left to the caller.
 */
export function formatOfficialPrice(
  price: number,
  component: DiscountComponent,
  tokenUnit: TokenUnit
): string {
  if (component === 'request') {
    return formatBillingCurrencyFromUSD(price, {
      digitsLarge: 4,
      digitsSmall: 4,
      abbreviate: false,
    })
  }
  return formatBillingCurrencyFromUSD(price / TOKEN_UNIT_DIVISORS[tokenUnit], {
    digitsLarge: 4,
    digitsSmall: 6,
    abbreviate: false,
  })
}

export function getDiscountTier(ratio: number): DiscountTier {
  if (ratio <= 0) return 'free'
  if (ratio <= 0.3) return 'deep'
  if (ratio <= 0.6) return 'big'
  return 'regular'
}

/**
 * Chinese "折": the price in tenths of the official price, rounded up so the
 * badge never overstates the discount (0.583 → "5.9").
 */
export function formatDiscountTenths(ratio: number): string {
  const tenths = Math.ceil(ratio * 100 - ROUNDING_EPSILON) / 10
  return String(Math.max(tenths, 0.1))
}

/** Percent off the official price, rounded down (0.583 → 41). */
export function getDiscountPercentOff(ratio: number): number {
  return Math.max(Math.floor((1 - ratio) * 100 + ROUNDING_EPSILON), 0)
}

/** Chinese interfaces express discounts in tenths of the price (折). */
export function usesTenthsDiscount(language: string | undefined): boolean {
  return (language ?? '').toLowerCase().startsWith('zh')
}
