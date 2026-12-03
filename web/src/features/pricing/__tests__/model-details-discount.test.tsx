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
import {
  QueryClient,
  QueryClientProvider,
  useQuery,
} from '@tanstack/react-query'
import {
  act,
  cleanup,
  render,
  renderHook,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import {
  getModelReferencePricing,
  MODEL_REFERENCE_PRICING_QUERY_KEY,
} from '@/features/model-pricing/api'
import { useUpdateOption } from '@/features/system-settings/hooks/use-update-option'
import { api } from '@/lib/api'

import { ModelDetailsContent } from '../components/model-details'
import { usePricingData } from '../hooks/use-pricing-data'
import { calculateTokenPrice } from '../lib/price'
import type { OfficialDiscount, PricingModel } from '../types'

vi.mock('@visactor/react-vchart', () => ({ VChart: () => null }))

const groups = {
  groupRatio: { default: 1, vip: 2.5 },
  usableGroup: {
    default: { desc: '', ratio: 1 },
    vip: { desc: '', ratio: 2.5 },
  },
}

function officialDiscount(
  components: OfficialDiscount['components'],
  official: OfficialDiscount['official']
): OfficialDiscount {
  return {
    ratio: Math.max(...Object.values(components)),
    components,
    official,
    reference_model: 'official-model',
  }
}

function tokenModel(overrides: Partial<PricingModel> = {}): PricingModel {
  return {
    id: 1,
    model_name: 'site-model',
    quota_type: 0,
    model_ratio: 0.5,
    completion_ratio: 4,
    cache_ratio: 0.1,
    enable_groups: ['default', 'vip'],
    group_ratio: groups.groupRatio,
    discount_badge_threshold: 0.95,
    // Input $1, output $4 and cached input $0.1 per 1M tokens.
    official_discount: officialDiscount(
      { input: 0.4, output: 0.4, cache_read: 0.4 },
      { input: 2.5, output: 10, cache_read: 0.25 }
    ),
    ...overrides,
  }
}

const clients: QueryClient[] = []

function renderDetails(model: PricingModel) {
  vi.spyOn(api, 'get').mockResolvedValue({ data: { data: { groups: [] } } })
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  clients.push(client)
  render(
    <QueryClientProvider client={client}>
      <ModelDetailsContent
        model={model}
        groupRatio={model.group_ratio ?? groups.groupRatio}
        usableGroup={groups.usableGroup}
        endpointMap={{}}
        autoGroups={[]}
        priceRate={1}
        usdExchangeRate={1}
        tokenUnit='M'
      />
    </QueryClientProvider>
  )
}

function basePriceSection() {
  const heading = screen.getByRole('heading', { name: 'Base Price' })
  return within(heading.parentElement as HTMLElement)
}

afterEach(() => {
  cleanup()
  clients.forEach((client) => client.clear())
  clients.length = 0
  vi.restoreAllMocks()
})

describe('official price on the model details', () => {
  it('refreshes both the catalogue price and admin preview when the quota unit changes', async () => {
    const client = new QueryClient({
      defaultOptions: { queries: { retry: false, staleTime: Infinity } },
    })
    clients.push(client)
    client.setQueryData(['status'], { quota_per_unit: 500000 })
    let unit = 500000
    vi.spyOn(api, 'get').mockImplementation(async (url) => {
      if (url === '/api/pricing') {
        return {
          data: {
            success: true,
            data: [tokenModel()],
            vendors: [],
            quota_per_unit: unit,
          },
        }
      }
      if (url === '/api/option/model_reference_pricing') {
        return {
          data: {
            success: true,
            previews: {
              'site-model': { base_ratio: unit === 500000 ? 0.5 : 1 },
            },
          },
        }
      }
      return { data: { success: true, data: { quota_per_unit: 500000 } } }
    })
    vi.spyOn(api, 'put').mockImplementation(async () => {
      unit = 250000
      return { data: { success: true } }
    })
    const { result } = renderHook(
      () => {
        const { models } = usePricingData()
        const preview = useQuery({
          queryKey: MODEL_REFERENCE_PRICING_QUERY_KEY,
          queryFn: getModelReferencePricing,
        })
        return {
          price: models[0] && calculateTokenPrice(models[0], 'input', 1),
          ratio: preview.data?.previews['site-model']?.base_ratio,
          update: useUpdateOption(),
        }
      },
      {
        wrapper: ({ children }) => (
          <QueryClientProvider client={client}>{children}</QueryClientProvider>
        ),
      }
    )
    await waitFor(() =>
      expect(result.current).toMatchObject({ price: 1, ratio: 0.5 })
    )
    await act(() =>
      result.current.update.mutateAsync({
        key: 'QuotaPerUnit',
        value: '250000',
      })
    )
    await waitFor(() =>
      expect(result.current).toMatchObject({ price: 2, ratio: 1 })
    )
  })

  it('uses the site quota unit for token prices and keeps the official USD quote', () => {
    renderDetails(
      tokenModel({
        quota_per_unit: 250000,
        official_discount: officialDiscount(
          { input: 0.8, output: 0.8, cache_read: 0.8 },
          { input: 2.5, output: 10, cache_read: 0.25 }
        ),
      })
    )
    const base = basePriceSection()
    expect(base.getByText('Input').parentElement).toHaveTextContent(
      /^Input\$2\s*\/ 1MOfficial price \$2\.5$/
    )
    expect(base.getByText('Output').parentElement).toHaveTextContent(
      /^Output\$8\s*\/ 1MOfficial price \$10$/
    )
    expect(base.getByText('Cached input').parentElement).toHaveTextContent(
      /^Cached input\$0\.2\s*\/ 1MOfficial price \$0\.25$/
    )
  })

  it('refreshes cached prices after changing how reasoning model names are billed', async () => {
    const client = new QueryClient()
    clients.push(client)
    const queries = [['pricing'], MODEL_REFERENCE_PRICING_QUERY_KEY]
    for (const key of queries) {
      client.setQueryData(key, {})
    }
    vi.spyOn(api, 'put').mockResolvedValue({ data: { success: true } })
    const { result } = renderHook(useUpdateOption, {
      wrapper: ({ children }) => (
        <QueryClientProvider client={client}>{children}</QueryClientProvider>
      ),
    })
    await act(() =>
      result.current.mutateAsync({
        key: 'global.thinking_model_blacklist',
        value: '["qwen3-max@thinking:on@effort:high"]',
      })
    )
    for (const key of queries) {
      expect(client.getQueryState(key)?.isInvalidated).toBe(true)
    }
  })

  it.each([0, 1])(
    'hides old prices of quota type %i when the active expression is missing',
    (quotaType) => {
      renderDetails(
        tokenModel({
          billing_mode: 'tiered_expr',
          quota_type: quotaType,
          model_price: 0.1,
          official_discount: undefined,
        })
      )
      expect(basePriceSection().getByText(/not configured/i)).toBeVisible()
      expect(screen.queryByRole('table')).not.toBeInTheDocument()
      expect(
        screen.queryByRole('img', { name: /official price discount/i })
      ).not.toBeInTheDocument()
    }
  )

  it('strikes through the official price beside each cheaper base price', () => {
    renderDetails(
      tokenModel({
        official_discount: officialDiscount(
          { input: 0.4, output: 1, cache_read: 0.4 },
          { input: 2.5, output: 4, cache_read: 0.25 }
        ),
      })
    )
    const base = basePriceSection()
    expect(base.getByText('Input').parentElement).toHaveTextContent(
      /^Input\$1\s*\/ 1MOfficial price \$2\.5$/
    )
    // The output costs the same as the official price.
    expect(base.getByText('Output').parentElement).not.toHaveTextContent(
      'Official price'
    )
    expect(base.getByText('Cached input').parentElement).toHaveTextContent(
      'Official price $0.25'
    )
    expect(base.getAllByText('Official price')).toHaveLength(2)
  })

  it('strikes through the official price of a per-request model', () => {
    renderDetails(
      tokenModel({
        quota_type: 1,
        model_price: 0.02,
        official_discount: {
          ratio: 0.5,
          components: { request: 0.5 },
          official: { request: 0.04 },
          reference_model: 'official-model',
        },
      })
    )
    expect(
      basePriceSection().getByText('Per request').parentElement
    ).toHaveTextContent('$0.02Official price $0.04')
  })

  it('strikes through the official price beside an expression base price', () => {
    renderDetails(
      tokenModel({
        billing_mode: 'tiered_expr',
        billing_expr: 'tier("base", p * 1 + c * 4)',
      })
    )
    const base = basePriceSection()
    expect(base.getAllByText('Official price')).toHaveLength(2)
    expect(base.getByText(/\$2\.5/, { selector: 's' })).toBeVisible()
    expect(base.getByText(/\$10/, { selector: 's' })).toBeVisible()
  })

  it('shows each group discount in the group pricing table and a dash where the group price is not lower', () => {
    renderDetails(tokenModel())
    const table = screen.getByRole('table')
    expect(
      within(table).getByRole('columnheader', {
        name: 'Official price discount',
      })
    ).toBeVisible()
    const [, defaultRow, vipRow] = within(table).getAllByRole('row')
    expect(
      within(defaultRow).getByRole('img', {
        name: 'Official price discount: 60% off',
      })
    ).toBeVisible()
    // The vip ratio of 2.5 brings the price to the official price.
    expect(within(vipRow).queryByRole('img')).not.toBeInTheDocument()
    expect(within(vipRow).getAllByRole('cell').at(-1)).toHaveTextContent('-')
  })

  it('shows the discount in each group header of an expression price', () => {
    renderDetails(
      tokenModel({
        billing_mode: 'tiered_expr',
        billing_expr: 'tier("base", p * 1 + c * 4)',
      })
    )
    expect(
      within(screen.getByText('1x').parentElement as HTMLElement).getByRole(
        'img',
        { name: 'Official price discount: 60% off' }
      )
    ).toBeVisible()
    expect(
      within(screen.getByText('2.5x').parentElement as HTMLElement).queryByRole(
        'img'
      )
    ).not.toBeInTheDocument()
  })

  it.each([
    ['token', { cache_ratio: undefined }, 2],
    [
      'request',
      {
        quota_type: 1,
        model_price: 0.1,
        official_discount: officialDiscount({ request: 0.5 }, { request: 0.2 }),
      },
      1,
    ],
    [
      'expression',
      {
        billing_mode: 'tiered_expr',
        billing_expr: 'tier("base", p * 1 + c * 4)',
      },
      2,
    ],
  ] as const)(
    'shows zero prices and the free badge for a 0x %s group',
    (_, pricing, count) => {
      renderDetails(
        tokenModel({
          ...pricing,
          enable_groups: ['default'],
          group_ratio: { default: 0 },
        })
      )
      const heading = screen.getByRole('heading', { name: 'Pricing by Group' })
      const group = within(heading.parentElement as HTMLElement)
      expect(group.getByText('0x')).toBeVisible()
      expect(group.getAllByRole('cell', { name: '$0' })).toHaveLength(count)
      expect(
        group.getByRole('img', {
          name: 'Official price discount: Free of charge',
        })
      ).toBeVisible()
    }
  )

  it('shows no official prices or discount column while the feature is off', () => {
    renderDetails(tokenModel({ discount_badge_threshold: undefined }))
    expect(screen.queryByText('Official price')).not.toBeInTheDocument()
    expect(
      screen.queryByRole('columnheader', { name: 'Official price discount' })
    ).not.toBeInTheDocument()
    expect(screen.queryByRole('img')).not.toBeInTheDocument()
  })
})
