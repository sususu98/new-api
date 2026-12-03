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
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { toast } from 'sonner'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { MODELS_DEV_PRESET_NAME } from '@/features/system-settings/models/constants'
import { api } from '@/lib/api'
import { formatTimestampToDate } from '@/lib/format'
import { useAuthStore } from '@/stores/auth-store'
import { usePricingPreferencesStore } from '@/stores/pricing-preferences-store'
import {
  DEFAULT_CURRENCY_CONFIG,
  useSystemConfigStore,
} from '@/stores/system-config-store'

import type { ModelReferencePricing } from '../api'
import {
  createOfficialPriceFormSchema,
  officialPriceFormValues,
  officialPriceFromForm,
} from '../official-price'
import { OfficialPriceDialog } from '../official-price-dialog'
import { OfficialPriceSummary } from '../official-price-summary'

function renderWithClient(ui: React.ReactNode) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  return render(<QueryClientProvider client={client}>{ui}</QueryClientProvider>)
}

function mockReferences(references: ModelReferencePricing = {}) {
  const get = vi
    .spyOn(api, 'get')
    .mockResolvedValue({ data: { success: true, data: references } })
  const patch = vi
    .spyOn(api, 'patch')
    .mockResolvedValue({ data: { success: true, data: {} } })
  return { get, patch }
}

beforeEach(() => {
  usePricingPreferencesStore.setState({ currency: 'USD' })
})

afterEach(() => {
  vi.restoreAllMocks()
  useAuthStore.getState().auth.setUser(null)
  useSystemConfigStore
    .getState()
    .setConfig({ currency: { ...DEFAULT_CURRENCY_CONFIG } })
  usePricingPreferencesStore.setState({ currency: 'USD' })
})

describe('official price form values', () => {
  it('stores a token price in the ratio form and reads it back', () => {
    const stored = officialPriceFromForm({
      mode: 'token',
      aliasOf: '',
      input: '2.5',
      output: '10',
      cacheRead: '0.25',
      request: '',
    })
    expect(stored).toEqual({
      model_ratio: 1.25,
      completion_ratio: 4,
      cache_ratio: 0.1,
    })
    expect(officialPriceFormValues(stored)).toMatchObject({
      mode: 'token',
      input: '2.5',
      output: '10',
      cacheRead: '0.25',
    })
  })

  it('stores a per-request price and leaves out an empty cache price', () => {
    expect(
      officialPriceFromForm({
        mode: 'request',
        aliasOf: '',
        input: '',
        output: '',
        cacheRead: '',
        request: '0.04',
      })
    ).toEqual({ model_price: 0.04 })
    expect(
      officialPriceFromForm({
        mode: 'token',
        aliasOf: '',
        input: '2',
        output: '8',
        cacheRead: '',
        request: '',
      })
    ).toEqual({ model_ratio: 1, completion_ratio: 4 })
  })

  it('retains the target of an alias and starts expression prices with blank amounts', () => {
    expect(officialPriceFormValues({ alias_of: 'other-model' })).toMatchObject({
      mode: 'alias',
      aliasOf: 'other-model',
    })
    expect(
      officialPriceFormValues({
        billing_mode: 'tiered_expr',
        billing_expr: 'tier("base", p * 2)',
      })
    ).toMatchObject({
      mode: 'token',
      input: '',
      output: '',
      cacheRead: '',
      request: '',
    })
  })
})

describe('official price dialog', () => {
  it('requires a positive input price and an output price before saving', async () => {
    const { patch } = mockReferences()
    const user = userEvent.setup()
    renderWithClient(
      <OfficialPriceDialog open onOpenChange={vi.fn()} modelName='gpt-x' />
    )

    await user.click(screen.getByRole('button', { name: 'Save' }))

    const input = screen.getByRole('textbox', { name: 'Input price' })
    expect(
      await screen.findByText('Enter a price greater than 0')
    ).toBeVisible()
    expect(screen.getByText('Enter the output price')).toBeVisible()
    expect(input).toHaveAttribute('aria-invalid', 'true')
    expect(patch).not.toHaveBeenCalled()
  })

  it('rejects negative or non-finite prices on token and request fields', async () => {
    const schema = createOfficialPriceFormSchema([])
    const invalidToken = schema.safeParse({
      mode: 'token',
      aliasOf: '',
      input: 'Infinity',
      output: '-1',
      cacheRead: 'abc',
      request: '',
    })
    expect(invalidToken.success).toBe(false)
    if (!invalidToken.success) {
      const byField = Object.fromEntries(
        invalidToken.error.issues.map((issue) => [
          String(issue.path[0]),
          issue.message,
        ])
      )
      expect(byField).toEqual({
        input: 'Enter a price greater than 0',
        output: 'Enter a finite, non-negative price',
        cacheRead: 'Enter a finite, non-negative price',
      })
    }

    const zeroOutput = schema.safeParse({
      mode: 'token',
      aliasOf: '',
      input: '2',
      output: '0',
      cacheRead: '0',
      request: '',
    })
    expect(zeroOutput.success).toBe(true)

    const infiniteRequest = schema.safeParse({
      mode: 'request',
      aliasOf: '',
      input: '',
      output: '',
      cacheRead: '',
      request: 'Infinity',
    })
    expect(infiniteRequest.success).toBe(false)
  })

  it('saves a token price for the model and closes', async () => {
    const { patch } = mockReferences()
    const success = vi.spyOn(toast, 'success')
    const onOpenChange = vi.fn()
    const user = userEvent.setup()
    renderWithClient(
      <OfficialPriceDialog open onOpenChange={onOpenChange} modelName='gpt-x' />
    )

    await user.type(screen.getByRole('textbox', { name: 'Input price' }), '2.5')
    await user.type(screen.getByRole('textbox', { name: 'Output price' }), '10')
    await user.click(screen.getByRole('button', { name: 'Save' }))

    await waitFor(() => expect(onOpenChange).toHaveBeenCalledWith(false))
    expect(patch).toHaveBeenCalledWith('/api/option/model_reference_pricing', {
      set: { 'gpt-x': { model_ratio: 1.25, completion_ratio: 4 } },
    })
    expect(success).toHaveBeenCalledWith('Official price saved')
  })

  it('converts a per-request price entered in the site currency to USD', async () => {
    useSystemConfigStore.getState().setConfig({
      currency: {
        ...DEFAULT_CURRENCY_CONFIG,
        quotaDisplayType: 'CNY',
        usdExchangeRate: 7,
      },
    })
    usePricingPreferencesStore.setState({ currency: 'site' })
    const { patch } = mockReferences()
    const user = userEvent.setup()
    renderWithClient(
      <OfficialPriceDialog open onOpenChange={vi.fn()} modelName='gpt-x' />
    )

    await user.click(screen.getByRole('button', { name: 'Per Request' }))
    expect(screen.getByRole('button', { name: 'Per Request' })).toHaveAttribute(
      'aria-pressed',
      'true'
    )
    await user.type(
      screen.getByRole('textbox', { name: 'Price per request' }),
      '0.28'
    )
    await user.click(screen.getByRole('button', { name: 'Save' }))

    await waitFor(() =>
      expect(patch).toHaveBeenCalledWith(
        '/api/option/model_reference_pricing',
        { set: { 'gpt-x': { model_price: 0.04 } } }
      )
    )
  })
})

describe('official price in the pricing editor', () => {
  beforeEach(() => {
    useAuthStore.getState().auth.setUser({ id: 1, username: 'root', role: 100 })
  })

  it('shows the effective rule, source and base ratio while allowing an exact override', async () => {
    const { get, patch } = mockReferences()
    get.mockResolvedValue({
      data: {
        success: true,
        data: {
          'gpt-4o-gizmo-*': { model_price: 1, source: '官方倍率预设(-100)' },
        },
        previews: {
          'gpt-4o-gizmo-demo': {
            reference_model: 'gpt-4o-gizmo-*',
            base_ratio: 1.25,
          },
        },
      },
    })
    const user = userEvent.setup()
    renderWithClient(<OfficialPriceSummary modelName='gpt-4o-gizmo-demo' />)
    expect(await screen.findByText('Same as gpt-4o-gizmo-*')).toBeVisible()
    expect(screen.getByText(/125%/)).toBeVisible()
    expect(screen.getByText(/Official pricing preset/)).toBeVisible()
    await user.click(screen.getByRole('button', { name: 'Set official price' }))
    await user.click(screen.getByRole('button', { name: 'Per Request' }))
    await user.type(
      screen.getByRole('textbox', { name: 'Price per request' }),
      '0.75'
    )
    await user.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() =>
      expect(patch).toHaveBeenCalledWith(
        '/api/option/model_reference_pricing',
        { set: { 'gpt-4o-gizmo-demo': { model_price: 0.75 } } }
      )
    )
  })

  it('offers to set a missing official price', async () => {
    mockReferences()
    const user = userEvent.setup()
    renderWithClient(<OfficialPriceSummary modelName='gpt-x' />)

    expect(
      await screen.findByText(
        'Not set. Models with an official price show a discount badge on the model square.'
      )
    ).toBeVisible()
    await user.click(screen.getByRole('button', { name: 'Set official price' }))
    expect(
      await screen.findByRole('dialog', { name: 'Official price of gpt-x' })
    ).toBeVisible()
  })

  it('shows the imported official price and edits it from the saved values', async () => {
    mockReferences({
      'gpt-x': {
        model_ratio: 1.25,
        completion_ratio: 4,
        source: 'models.dev',
        updated_at: 1_790_000_000,
      },
    })
    const user = userEvent.setup()
    renderWithClient(<OfficialPriceSummary modelName='gpt-x' />)

    const section = await screen.findByRole('region', {
      name: 'Official price',
    })
    await waitFor(() => expect(section).toHaveTextContent('Input: $2.5'))
    expect(section).toHaveTextContent('Output: $10')
    expect(section).toHaveTextContent('models.dev')

    await user.click(
      screen.getByRole('button', { name: 'Edit official price' })
    )
    expect(screen.getByRole('textbox', { name: 'Input price' })).toHaveValue(
      '2.5'
    )
    expect(screen.getByRole('textbox', { name: 'Output price' })).toHaveValue(
      '10'
    )
  })

  it('stays hidden from administrators who cannot edit prices', () => {
    useAuthStore.getState().auth.setUser({ id: 2, username: 'admin', role: 10 })
    const { get } = mockReferences()
    const { container } = renderWithClient(
      <OfficialPriceSummary modelName='gpt-x' />
    )

    expect(container).toBeEmptyDOMElement()
    expect(get).not.toHaveBeenCalled()
  })

  it('replaces a direct price with a reference to an eligible model', async () => {
    const { patch } = mockReferences({
      'gpt-x': { model_price: 0.4 },
      'official-model': { model_ratio: 2, source: MODELS_DEV_PRESET_NAME },
      'another-alias': { alias_of: 'official-model' },
      'legacy-reseller': { model_price: 0.01, source: 'Reseller(7)' },
    })
    const user = userEvent.setup()
    renderWithClient(<OfficialPriceSummary modelName='gpt-x' />)
    await user.click(
      await screen.findByRole('button', { name: 'Edit official price' })
    )
    await user.click(screen.getByRole('button', { name: 'Use another model' }))
    await user.click(screen.getByRole('button', { name: 'Save' }))

    const target = screen.getByRole('combobox', {
      name: 'Model with an official price',
    })
    expect(
      await screen.findByText('Select a model with an official price.')
    ).toBeVisible()
    expect(target).toHaveAttribute('aria-invalid', 'true')
    expect(patch).not.toHaveBeenCalled()
    await user.click(target)
    expect(
      screen.getByRole('combobox', {
        name: 'Model with an official price',
        expanded: true,
      })
    ).toBe(target)
    const options = await screen.findAllByRole('option')
    expect(options.map((option) => option.textContent)).toEqual([
      'official-model',
    ])
    await user.keyboard('{ArrowDown}{Enter}')
    expect(target).toHaveValue('official-model')
    await user.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() =>
      expect(patch).toHaveBeenCalledWith(
        '/api/option/model_reference_pricing',
        {
          set: { 'gpt-x': { alias_of: 'official-model' } },
        }
      )
    )
  })

  it('shows the inherited price and its update time and refreshes them when the alias changes', async () => {
    const references = {
      'gpt-x': { alias_of: 'official-model', updated_at: 1_700_000_000 },
      'official-model': {
        model_ratio: 2,
        completion_ratio: 3,
        updated_at: 1_790_000_000,
        source: MODELS_DEV_PRESET_NAME,
      },
      'other-model': { model_price: 0.1 },
    }
    const { get, patch } = mockReferences(references)
    const user = userEvent.setup()
    renderWithClient(<OfficialPriceSummary modelName='gpt-x' />)
    const section = screen.getByRole('region', { name: 'Official price' })
    await screen.findByText('Same as official-model')
    expect(section).toHaveTextContent('Input: $4')
    expect(section).toHaveTextContent('Output: $12')
    expect(section).toHaveTextContent('models.dev pricing preset')
    expect(section).toHaveTextContent(formatTimestampToDate(1_790_000_000))
    expect(section).not.toHaveTextContent(formatTimestampToDate(1_700_000_000))

    await user.click(
      screen.getByRole('button', { name: 'Edit official price' })
    )
    expect(
      screen.getByRole('button', { name: 'Use another model' })
    ).toHaveAttribute('aria-pressed', 'true')
    const target = screen.getByRole('combobox', {
      name: 'Model with an official price',
    })
    expect(target).toHaveValue('official-model')
    await user.click(target)
    await user.click(await screen.findByRole('option', { name: 'other-model' }))
    get.mockResolvedValue({
      data: {
        success: true,
        data: { ...references, 'gpt-x': { alias_of: 'other-model' } },
      },
    })
    await user.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() =>
      expect(patch).toHaveBeenCalledWith(
        '/api/option/model_reference_pricing',
        {
          set: { 'gpt-x': { alias_of: 'other-model' } },
        }
      )
    )
    expect(await screen.findByText('Same as other-model')).toBeVisible()
    expect(section).toHaveTextContent('Entered manually')
    expect(section).not.toHaveTextContent('models.dev pricing preset')
  })

  it.each<{ references: ModelReferencePricing; reason: string }>([
    { references: {}, reason: 'Set an official price on another model first.' },
    {
      references: {
        'renamed-model': { alias_of: 'gpt-x' },
        'other-model': { model_price: 2 },
      },
      reason: 'Other models use this price. Change their references first.',
    },
  ])(
    'keeps manual editing available when an alias cannot be saved: $reason',
    async ({ references, reason }) => {
      const { patch } = mockReferences({
        'gpt-x': { model_price: 1 },
        ...references,
      })
      const user = userEvent.setup()
      renderWithClient(<OfficialPriceSummary modelName='gpt-x' />)
      await user.click(
        await screen.findByRole('button', { name: 'Edit official price' })
      )
      await user.click(
        screen.getByRole('button', { name: 'Use another model' })
      )
      expect(screen.getByText(reason)).toBeVisible()
      expect(
        screen.getByRole('combobox', { name: 'Model with an official price' })
      ).toBeDisabled()
      expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled()
      await user.click(screen.getByRole('button', { name: 'Per Request' }))
      expect(
        screen.getByRole('textbox', { name: 'Price per request' })
      ).toHaveValue('1')
      expect(screen.getByRole('button', { name: 'Save' })).toBeEnabled()
      expect(patch).not.toHaveBeenCalled()
    }
  )

  it('keeps the edit action available when official price details are collapsed', async () => {
    mockReferences({
      'gpt-x': { alias_of: 'official-model' },
      'official-model': { model_price: 1 },
    })
    const user = userEvent.setup()
    renderWithClient(<OfficialPriceSummary modelName='gpt-x' />)
    expect(await screen.findByText('Same as official-model')).toBeVisible()
    const toggle = screen.getByRole('button', { name: 'Official price' })
    expect(toggle).toHaveAttribute('aria-expanded', 'true')
    toggle.focus()
    await user.keyboard('{Enter}')
    expect(toggle).toHaveAttribute('aria-expanded', 'false')
    await waitFor(() =>
      expect(
        screen.queryByText('Same as official-model')
      ).not.toBeInTheDocument()
    )
    expect(
      screen.getByRole('button', { name: 'Edit official price' })
    ).toBeEnabled()
    await user.keyboard('{Enter}')
    expect(await screen.findByText('Same as official-model')).toBeVisible()
  })

  it('keeps a legacy target visible but requires an eligible target before saving an alias', async () => {
    const references = {
      'gpt-x': { alias_of: 'old-price' },
      'old-price': { model_price: 0.1, source: 'Reseller(7)' },
      'official-model': { model_price: 1 },
    }
    const { patch } = mockReferences(references)
    const user = userEvent.setup()
    renderWithClient(
      <OfficialPriceDialog
        open
        onOpenChange={vi.fn()}
        modelName='gpt-x'
        references={references}
      />
    )
    const target = screen.getByRole('combobox', {
      name: 'Model with an official price',
    })
    expect(target).toHaveValue('old-price')
    await user.click(screen.getByRole('button', { name: 'Save' }))
    expect(
      await screen.findByText('Select a model with an official price.')
    ).toBeVisible()
    expect(patch).not.toHaveBeenCalled()
    await user.click(target)
    const options = await screen.findAllByRole('option')
    expect(options.map((option) => option.textContent)).toEqual([
      'official-model',
    ])
  })
})
