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
import { act, cleanup, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import i18next from 'i18next'
import { afterEach, describe, expect, it } from 'vitest'

import ja from '@/i18n/locales/ja.json'
import zhTW from '@/i18n/locales/zh-TW.json'
import zh from '@/i18n/locales/zh.json'

import { ModelCard } from '../components/model-card'
import { ModelDiscountBadge } from '../components/model-discount-badge'
import type { OfficialDiscount, PricingModel } from '../types'

function officialDiscount(ratio: number): OfficialDiscount {
  return {
    ratio,
    components: { input: ratio, output: ratio },
    official: { input: 2.5, output: 10 },
    reference_model: 'gpt-official',
    source: 'models_dev',
  }
}

function discountedModel(overrides: Partial<PricingModel> = {}): PricingModel {
  return {
    id: 1,
    model_name: 'agy-gpt',
    quota_type: 0,
    model_ratio: 0.5,
    completion_ratio: 4,
    enable_groups: ['default'],
    group_ratio: { default: 1 },
    discount_badge_threshold: 0.95,
    official_discount: officialDiscount(0.4),
    ...overrides,
  }
}

afterEach(async () => {
  cleanup()
  await i18next.changeLanguage('en')
})

describe('official price discount badge', () => {
  it('names the discount for assistive technology and is reachable by keyboard', async () => {
    render(<ModelDiscountBadge model={discountedModel()} />)
    const badge = screen.getByRole('img', {
      name: 'Official price discount: 60% off',
    })
    expect(badge).toHaveTextContent('60% off')
    expect(badge).toHaveAttribute('data-tier', 'big')
    await userEvent.setup().tab()
    expect(badge).toHaveFocus()
  })

  it.each([
    { language: 'zhCN', resources: zh.translation, name: '官方价折扣：4折' },
    { language: 'zhTW', resources: zhTW.translation, name: '官方價折扣：4折' },
  ])(
    'shows the discount in tenths of the price in $language',
    async ({ language, resources, name }) => {
      i18next.addResourceBundle(language, 'translation', resources, true, true)
      await i18next.changeLanguage(language)
      render(<ModelDiscountBadge model={discountedModel()} />)
      expect(screen.getByRole('img', { name })).toHaveTextContent('4折')
    }
  )

  it('switches from tenths to percent off when the interface language changes', async () => {
    i18next.addResourceBundle('zhCN', 'translation', zh.translation, true, true)
    i18next.addResourceBundle('ja', 'translation', ja.translation, true, true)
    await i18next.changeLanguage('zhCN')
    render(<ModelDiscountBadge model={discountedModel()} />)
    expect(screen.getByRole('img')).toHaveTextContent('4折')
    await act(() => i18next.changeLanguage('ja'))
    expect(screen.getByRole('img')).toHaveTextContent('60%オフ')
  })

  it('reveals the official price of each component and the included group ratio on focus', async () => {
    const model = discountedModel({
      enable_groups: ['vip'],
      group_ratio: { vip: 1.5 },
    })
    render(
      <ModelDiscountBadge model={model} options={{ selectedGroup: 'vip' }} />
    )
    expect(
      screen.getByRole('img', { name: 'Official price discount: 40% off' })
    ).toBeVisible()
    await userEvent.setup().tab()
    const tooltip = await screen.findByText('Compared with the official price')
    const content = tooltip.parentElement
    expect(content).toHaveTextContent('Input: $2.5 / 1M → 40% off')
    expect(content).toHaveTextContent('Output: $10 / 1M → 40% off')
    expect(content).toHaveTextContent('Includes group ratio 1.5x')
    expect(content).not.toHaveTextContent('gpt-official')
    expect(content).toHaveTextContent('models.dev pricing preset')
  })

  it('omits private source names from old server responses', async () => {
    render(
      <ModelDiscountBadge
        model={discountedModel({
          official_discount: {
            ...officialDiscount(0.4),
            source: 'Private reseller(7)',
          },
        })}
      />
    )
    await userEvent.setup().tab()
    const tooltip = (
      await screen.findByText('Compared with the official price')
    ).parentElement
    expect(tooltip).not.toHaveTextContent('Private reseller')
    expect(tooltip).not.toHaveTextContent('gpt-official')
  })

  it.each([
    { ratio: 0, tier: 'free', label: 'Free of charge' },
    { ratio: 0.2, tier: 'deep', label: '80% off' },
    { ratio: 0.8, tier: 'regular', label: '20% off' },
  ])(
    'marks a $ratio price ratio with the $tier tier',
    ({ ratio, tier, label }) => {
      render(
        <ModelDiscountBadge
          model={discountedModel({
            official_discount: officialDiscount(ratio),
          })}
        />
      )
      const badge = screen.getByRole('img', {
        name: `Official price discount: ${label}`,
      })
      expect(badge).toHaveAttribute('data-tier', tier)
    }
  )

  it('renders nothing when the feature is off or the price is above the threshold', () => {
    const { container, rerender } = render(
      <ModelDiscountBadge
        model={discountedModel({ discount_badge_threshold: undefined })}
      />
    )
    expect(container).toBeEmptyDOMElement()
    rerender(
      <ModelDiscountBadge
        model={discountedModel({ discount_badge_threshold: 0.3 })}
      />
    )
    expect(container).toBeEmptyDOMElement()
  })

  it('shows the badge on a model card with the recharge price included', () => {
    render(
      <ModelCard
        model={discountedModel()}
        onClick={() => {}}
        showRechargePrice
        priceRate={3.5}
        usdExchangeRate={7}
      />
    )
    expect(
      screen.getByRole('img', { name: 'Official price discount: 80% off' })
    ).toHaveAttribute('data-tier', 'deep')
  })
})
