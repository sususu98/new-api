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
import { Flame, Gift } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Badge } from '@/components/ui/badge'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { formatTimestampToDate } from '@/lib/format'
import { cn } from '@/lib/utils'

import { DEFAULT_TOKEN_UNIT } from '../constants'
import {
  formatDiscountTenths,
  formatOfficialPrice,
  getDiscountPercentOff,
  getDisplayDiscount,
  usesTenthsDiscount,
  type DiscountTier,
  type DisplayDiscountOptions,
} from '../lib/discount'
import type { DiscountComponent, PricingModel, TokenUnit } from '../types'
import { ModelPromotionCountdown } from './model-promotion-countdown'

// Intensity grows with the discount; white text keeps AA contrast on the
// filled tiers in both themes.
const TIER_CLASS: Record<DiscountTier, string> = {
  free: 'border-transparent bg-emerald-700 text-white',
  deep: 'discount-badge-shine border-transparent bg-linear-to-r from-rose-600 to-orange-700 text-white',
  big: 'border-transparent bg-orange-700 text-white',
  regular: 'border-warning/40 bg-warning/10 text-warning',
}

const COMPONENT_LABEL_KEYS: Record<DiscountComponent, string> = {
  input: 'Input',
  output: 'Output',
  cache_read: 'Cached',
  request: 'Per request',
}

const COMPONENT_ORDER: DiscountComponent[] = [
  'input',
  'output',
  'cache_read',
  'request',
]

export interface ModelDiscountBadgeProps {
  model: PricingModel
  options?: DisplayDiscountOptions & { tokenUnit?: TokenUnit }
  /** Counts down the model's limited-time offer beside the badge. */
  showPromotion?: boolean
  className?: string
}

/** Shows how the displayed price compares with the official price. */
export function ModelDiscountBadge(props: ModelDiscountBadgeProps) {
  const { t, i18n } = useTranslation()
  const options = props.options ?? {}
  const discount = getDisplayDiscount(props.model, options)
  const official = props.model.official_discount
  if (!discount || !official) return null

  const tenths = usesTenthsDiscount(i18n.resolvedLanguage || i18n.language)
  const formatRatio = (ratio: number) => {
    if (ratio <= 0) return t('Free of charge')
    if (tenths) {
      return t('{{tenths}}/10 of the price', {
        tenths: formatDiscountTenths(ratio),
      })
    }
    return t('{{percent}}% off', { percent: getDiscountPercentOff(ratio) })
  }
  const label = formatRatio(discount.ratio)
  let sourceLabel: string | undefined
  if (official.source === 'official_preset') {
    sourceLabel = t('Official pricing preset')
  } else if (official.source === 'models_dev') {
    sourceLabel = t('models.dev pricing preset')
  } else if (official.source === 'manual') {
    sourceLabel = t('Entered manually')
  }
  const tokenUnit = options.tokenUnit ?? DEFAULT_TOKEN_UNIT
  const tokenUnitLabel = tokenUnit === 'K' ? '1K' : '1M'
  const formatOfficialPriceWithUnit = (component: DiscountComponent) => {
    const price = official.official[component]
    if (typeof price !== 'number') return null
    const unit = component === 'request' ? t('request') : tokenUnitLabel
    return `${formatOfficialPrice(price, component, tokenUnit)} / ${unit}`
  }
  const rows = COMPONENT_ORDER.filter(
    (component) => typeof discount.components[component] === 'number'
  )
  let TierIcon = null
  if (discount.tier === 'free') TierIcon = Gift
  if (discount.tier === 'deep') TierIcon = Flame

  const badge = (
    <Tooltip>
      <TooltipTrigger
        render={
          <Badge
            role='img'
            tabIndex={0}
            data-tier={discount.tier}
            aria-label={t('Official price discount: {{label}}', { label })}
            className={cn(
              'cursor-default font-semibold tabular-nums',
              TIER_CLASS[discount.tier],
              props.className
            )}
          />
        }
      >
        {TierIcon && <TierIcon aria-hidden='true' />}
        {label}
      </TooltipTrigger>
      <TooltipContent className='flex-col items-start gap-1 text-left'>
        <span className='font-medium'>
          {t('Compared with the official price')}
        </span>
        {rows.map((component) => {
          const price = formatOfficialPriceWithUnit(component)
          return (
            <span key={component} className='tabular-nums'>
              {t(COMPONENT_LABEL_KEYS[component])}: {price && `${price} → `}
              {formatRatio(discount.components[component] ?? 0)}
            </span>
          )
        })}
        {discount.groupRatio !== 1 && (
          <span className='opacity-80'>
            {t('Includes group ratio {{ratio}}x', {
              ratio: discount.groupRatio,
            })}
          </span>
        )}
        {discount.rechargeFactor !== 1 && (
          <span className='opacity-80'>{t('Includes the recharge rate')}</span>
        )}
        {official.sampled && (
          <span className='opacity-80'>
            {t(
              'Reference prices are for a short request. Discounts use the least favorable sampled rate.'
            )}
          </span>
        )}
        {(sourceLabel || official.updated_at) && (
          <span className='opacity-80'>
            {[
              sourceLabel,
              official.updated_at && formatTimestampToDate(official.updated_at),
            ]
              .filter(Boolean)
              .join(' · ')}
          </span>
        )}
      </TooltipContent>
    </Tooltip>
  )
  const promotionEndsAt = props.model.promotion_ends_at
  if (!props.showPromotion || !promotionEndsAt) return badge
  return (
    <span className='inline-flex min-w-0 flex-wrap items-center justify-end gap-1.5'>
      {badge}
      <ModelPromotionCountdown endsAt={promotionEndsAt} />
    </span>
  )
}

/** The official price, struck through beside a cheaper displayed price. */
export function StruckOfficialPrice(props: {
  price: number
  component: DiscountComponent
  tokenUnit: TokenUnit
}) {
  const { t } = useTranslation()
  return (
    <span className='text-muted-foreground ml-1.5 inline-block text-xs font-normal whitespace-nowrap'>
      {t('Official price')}{' '}
      <s>
        {formatOfficialPrice(props.price, props.component, props.tokenUnit)}
      </s>
    </span>
  )
}
