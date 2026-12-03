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
import {
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { toast } from 'sonner'
import { afterEach, describe, expect, it, vi } from 'vitest'

import type { ModelReferencePricing } from '@/features/model-pricing/api'
import { MODELS_DEV_PRESET_NAME } from '@/features/system-settings/models/constants'
import { api } from '@/lib/api'

import { ModelSquareDiscountDialog } from '../components/dialogs/model-square-discount-dialog'

function mockApi(
  saved: Record<string, string>,
  references: ModelReferencePricing = {},
  previews: Record<
    string,
    { reference_model: string; base_ratio?: number }
  > = {}
) {
  vi.spyOn(api, 'get').mockImplementation(async (url: string) => {
    if (url === '/api/option/') {
      const data = Object.entries(saved).map(([key, value]) => ({
        key,
        value,
      }))
      return { data: { success: true, data } }
    }
    if (url === '/api/option/model_reference_pricing') {
      return { data: { success: true, data: references, previews } }
    }
    if (url === '/api/models/square_usage') {
      const data = ['gpt-official', 'agy-gpt'].map((name) => ({
        model_name: name,
        below_official_price: name === 'gpt-official',
        vendor_name: 'Acme',
        requests: 0,
        tokens: 0,
      }))
      return { data: { success: true, data } }
    }
    return { data: { success: true, data: {} } }
  })
  return {
    put: vi.spyOn(api, 'put').mockResolvedValue({ data: { success: true } }),
    patch: vi
      .spyOn(api, 'patch')
      .mockResolvedValue({ data: { success: true, data: {} } }),
  }
}

function renderDialog(onOpenChange = vi.fn()) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  render(
    <QueryClientProvider client={client}>
      <ModelSquareDiscountDialog open onOpenChange={onOpenChange} />
    </QueryClientProvider>
  )
}

const officialPrice: ModelReferencePricing = {
  'gpt-official': {
    model_ratio: 1.25,
    completion_ratio: 8,
    source: MODELS_DEV_PRESET_NAME,
    updated_at: 1_790_000_000,
  },
}

afterEach(() => {
  vi.restoreAllMocks()
})

describe('model square discount badge dialog', () => {
  it('starts switched off and saves the enabled switch with the threshold as a ratio', async () => {
    const { put } = mockApi({})
    const onOpenChange = vi.fn()
    const user = userEvent.setup()
    renderDialog(onOpenChange)

    const enabled = await screen.findByRole('switch', {
      name: /Show discount badges/,
    })
    await waitFor(() => expect(enabled).toBeEnabled())
    expect(enabled).not.toBeChecked()
    const threshold = screen.getByRole('spinbutton', {
      name: 'Show a badge at or below this share of the official price',
    })
    expect(threshold).toHaveValue(95)
    await user.click(enabled)
    await user.clear(threshold)
    await user.type(threshold, '90')
    await user.click(screen.getByRole('button', { name: 'Save' }))

    await waitFor(() => expect(onOpenChange).toHaveBeenCalledWith(false))
    expect(put).toHaveBeenCalledWith('/api/option/', {
      key: 'model_square_setting.discount_badge_enabled',
      value: true,
    })
    expect(put).toHaveBeenCalledWith('/api/option/', {
      key: 'model_square_setting.discount_badge_threshold',
      value: '0.9',
    })
  })

  it.each(['0', '101', ''])(
    'marks a threshold of "%s" invalid and blocks saving',
    async (value) => {
      mockApi({ 'model_square_setting.discount_badge_enabled': 'true' })
      const user = userEvent.setup()
      renderDialog()
      const threshold = await screen.findByRole('spinbutton', {
        name: 'Show a badge at or below this share of the official price',
      })
      await waitFor(() => expect(threshold).toBeEnabled())
      await user.clear(threshold)
      if (value) await user.type(threshold, value)
      expect(threshold).toHaveAttribute('aria-invalid', 'true')
      expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled()
    }
  )

  it('previews zero and above-official base ratios with badges disabled and keeps inherited rules intact', async () => {
    mockApi({}, officialPrice, {
      'gpt-official': { reference_model: 'gpt-official', base_ratio: 0 },
      'gpt-4o-gizmo-demo': {
        reference_model: 'gpt-official',
        base_ratio: 1.25,
      },
    })
    renderDialog()
    const inherited = await screen.findByRole('row', {
      name: /gpt-4o-gizmo-demo/,
    })
    expect(inherited).toHaveTextContent('125%')
    expect(inherited).toHaveTextContent('models.dev')
    expect(
      within(inherited).getByRole('button', { name: /Remove official price/ })
    ).toBeDisabled()
    expect(
      screen.getByRole('cell', { name: 'gpt-official' }).closest('tr')
    ).toHaveTextContent('0%')
  })

  it('lists official prices with their source and removes one only after confirmation', async () => {
    const { patch } = mockApi(
      {},
      {
        ...officialPrice,
        'agy-gpt': { alias_of: 'gpt-official' },
        'typed-model': { model_price: 0.1 },
      }
    )
    const user = userEvent.setup()
    renderDialog()

    const priced = (
      await screen.findByRole('cell', { name: 'gpt-official' })
    ).closest('tr')
    expect(priced).toHaveTextContent('Input: $2.5')
    expect(priced).toHaveTextContent('models.dev')
    expect(
      screen.getByRole('cell', { name: 'agy-gpt' }).closest('tr')
    ).toHaveTextContent('Same as gpt-official')
    expect(
      screen.getByRole('cell', { name: 'typed-model' }).closest('tr')
    ).toHaveTextContent('Entered manually')

    await user.click(
      screen.getByRole('button', {
        name: 'Remove official price of gpt-official',
      })
    )
    const confirm = screen.getByRole('alertdialog', {
      name: 'Remove official reference price?',
    })
    expect(patch).not.toHaveBeenCalled()
    await user.click(within(confirm).getByRole('button', { name: 'Remove' }))

    await waitFor(() =>
      expect(patch).toHaveBeenCalledWith(
        '/api/option/model_reference_pricing',
        { delete: ['gpt-official'] }
      )
    )
  })

  it('adds a renamed model as an alias of a model with an official price', async () => {
    const { patch } = mockApi(
      {},
      {
        ...officialPrice,
        'old-reseller': { model_price: 0.01, source: 'Reseller(7)' },
        'another-alias': { alias_of: 'gpt-official' },
      }
    )
    const user = userEvent.setup()
    renderDialog()

    const add = await screen.findByRole('button', { name: 'Add alias' })
    expect(add).toBeDisabled()
    await user.click(screen.getByRole('combobox', { name: 'Renamed model' }))
    expect(
      screen.queryByRole('option', { name: /gpt-official/ })
    ).not.toBeInTheDocument()
    await user.click(await screen.findByRole('option', { name: /agy-gpt/ }))
    await user.click(
      screen.getByRole('combobox', { name: 'Model with an official price' })
    )
    const options = await screen.findAllByRole('option')
    expect(options.map((option) => option.textContent)).toEqual([
      'gpt-official',
    ])
    await user.click(options[0])
    await user.click(add)

    await waitFor(() =>
      expect(patch).toHaveBeenCalledWith(
        '/api/option/model_reference_pricing',
        { set: { 'agy-gpt': { alias_of: 'gpt-official' } } }
      )
    )
  })

  it('edits an official price from the list starting from its saved values', async () => {
    const { patch } = mockApi({}, officialPrice)
    const user = userEvent.setup()
    renderDialog()

    await user.click(
      await screen.findByRole('button', {
        name: 'Edit official price of gpt-official',
      })
    )
    const editor = screen.getByRole('dialog', {
      name: 'Official price of gpt-official',
    })
    expect(
      within(editor).getByRole('textbox', { name: 'Input price' })
    ).toHaveValue('2.5')
    const output = within(editor).getByRole('textbox', {
      name: 'Output price',
    })
    expect(output).toHaveValue('20')
    await user.clear(output)
    await user.type(output, '15')
    await user.click(within(editor).getByRole('button', { name: 'Save' }))

    await waitFor(() =>
      expect(patch).toHaveBeenCalledWith(
        '/api/option/model_reference_pricing',
        { set: { 'gpt-official': { model_ratio: 1.25, completion_ratio: 6 } } }
      )
    )
  })

  it('replaces an alias with a manual price for that model alone', async () => {
    const { patch } = mockApi(
      {},
      { ...officialPrice, 'agy-gpt': { alias_of: 'gpt-official' } }
    )
    const user = userEvent.setup()
    renderDialog()
    await user.click(
      await screen.findByRole('button', {
        name: 'Edit official price of agy-gpt',
      })
    )
    const editor = within(
      screen.getByRole('dialog', { name: 'Official price of agy-gpt' })
    )
    expect(
      editor.getByRole('combobox', { name: 'Model with an official price' })
    ).toHaveValue('gpt-official')
    await user.click(editor.getByRole('button', { name: 'Per Request' }))
    await user.type(
      editor.getByRole('textbox', { name: 'Price per request' }),
      '0.2'
    )
    await user.click(editor.getByRole('button', { name: 'Save' }))
    await waitFor(() =>
      expect(patch).toHaveBeenCalledWith(
        '/api/option/model_reference_pricing',
        {
          set: { 'agy-gpt': { model_price: 0.2 } },
        }
      )
    )
  })
})

describe('official price refresh and limited-time offers', () => {
  const presetPrice: ModelReferencePricing = {
    'gpt-official': {
      model_ratio: 1.25,
      completion_ratio: 8,
      source: 'models.dev 价格预设(-101)',
      updated_at: 1_790_000_000,
    },
  }
  const PROMOTIONS_KEY = 'model_square_setting.promotion_ends_at'
  // Local times, as the picker reads them.
  const offerEnd = new Date(2099, 0, 15, 12, 0, 0)
  const toSeconds = (date: Date) => Math.floor(date.getTime() / 1000)

  it('refreshes the imported official prices now and reports the outcome', async () => {
    mockApi({}, presetPrice)
    const post = vi.spyOn(api, 'post').mockResolvedValue({
      data: {
        success: true,
        data: {
          updated: 1,
          unchanged: 2,
          not_quoted: 0,
          pending_review: 3,
          failed_sources: ['官方倍率预设(-100)'],
        },
      },
    })
    const warning = vi.spyOn(toast, 'warning')
    const success = vi.spyOn(toast, 'success')
    const error = vi.spyOn(toast, 'error')
    const user = userEvent.setup()
    renderDialog()

    const refresh = await screen.findByRole('button', { name: 'Refresh now' })
    await waitFor(() => expect(refresh).toBeEnabled())
    await user.click(refresh)

    await waitFor(() =>
      expect(post).toHaveBeenCalledWith(
        '/api/option/model_reference_pricing/refresh'
      )
    )
    await waitFor(() =>
      expect(success).toHaveBeenCalledWith(
        'Official prices refreshed: 1 changed, 2 unchanged, 0 no longer listed'
      )
    )
    expect(warning).toHaveBeenCalledWith('Official prices awaiting review: 3')
    expect(error).toHaveBeenCalledWith(
      'Could not fetch Official pricing preset'
    )
  })

  it.each([
    { label: 'Accept new price', accept: true },
    { label: 'Keep current price as manual', accept: false },
  ])('reviews the displayed quote with "$label"', async ({ label, accept }) => {
    const quote = { model_price: 2, source: 'models.dev 价格预设(-101)' }
    const { patch } = mockApi(
      {},
      {
        'gpt-official': {
          model_price: 1,
          source: quote.source,
          pending: quote,
        },
      }
    )
    renderDialog()
    const pending = await screen.findByText('New quote awaiting review')
    expect(pending.parentElement).toHaveTextContent('$2')
    await userEvent.setup().click(screen.getByRole('button', { name: label }))
    await waitFor(() =>
      expect(patch).toHaveBeenCalledWith(
        '/api/option/model_reference_pricing',
        { review: { model: 'gpt-official', quote, accept } }
      )
    )
  })

  it('marks an expired offer still below official price and removes it on request', async () => {
    const deadline = Math.floor(Date.now() / 1000) - 300
    const { put } = mockApi(
      { [PROMOTIONS_KEY]: JSON.stringify({ 'gpt-official': deadline }) },
      presetPrice
    )
    const user = userEvent.setup()
    renderDialog()
    const row = await screen.findByRole('row', { name: /gpt-official/ })
    expect(row).toHaveTextContent('Ended')
    expect(row).toHaveTextContent('Base price still below official price')
    await user.click(
      within(row).getByRole('button', {
        name: 'Set limited-time offer for gpt-official',
      })
    )
    await user.click(screen.getByRole('button', { name: 'Remove ended offer' }))
    await waitFor(() =>
      expect(put).toHaveBeenCalledWith('/api/option/', {
        key: PROMOTIONS_KEY,
        value: '{}',
      })
    )
  })

  it('offers no refresh when no official price came from a pricing preset', async () => {
    mockApi({}, { 'gpt-official': { model_price: 1, source: 'models.dev' } })
    renderDialog()

    await screen.findByRole('cell', { name: 'gpt-official' })
    expect(screen.getByRole('button', { name: 'Refresh now' })).toBeDisabled()
  })

  it('saves the daily refresh switch', async () => {
    const { put } = mockApi({})
    const user = userEvent.setup()
    renderDialog()

    const autoRefresh = await screen.findByRole('switch', {
      name: /Refresh official prices daily/,
    })
    await waitFor(() => expect(autoRefresh).toBeEnabled())
    expect(autoRefresh).not.toBeChecked()
    await user.click(autoRefresh)
    await user.click(screen.getByRole('button', { name: 'Save' }))

    await waitFor(() =>
      expect(put).toHaveBeenCalledWith('/api/option/', {
        key: 'model_square_setting.official_price_auto_refresh',
        value: true,
      })
    )
  })

  it('preserves recently ended offers and prunes old deadlines while saving', async () => {
    const yesterday = Math.floor(Date.now() / 1000) - 86400
    const { put } = mockApi(
      {
        [PROMOTIONS_KEY]: JSON.stringify({
          'gpt-official': toSeconds(offerEnd),
          'ended-model': 1_000,
          'just-ended': yesterday,
        }),
      },
      officialPrice
    )
    const user = userEvent.setup()
    renderDialog()

    const row = (
      await screen.findByRole('cell', { name: 'gpt-official' })
    ).closest('tr')
    await waitFor(() => expect(row).toHaveTextContent('2099-01-15 12:00:00'))
    await user.click(
      screen.getByRole('button', {
        name: 'Set limited-time offer for gpt-official',
      })
    )
    const editor = screen.getByRole('dialog', {
      name: 'Limited-time offer for gpt-official',
    })
    fireEvent.change(within(editor).getByLabelText('Time'), {
      target: { value: '18:30:00' },
    })
    await user.click(within(editor).getByRole('button', { name: 'Save' }))

    await waitFor(() =>
      expect(put).toHaveBeenCalledWith('/api/option/', {
        key: PROMOTIONS_KEY,
        value: JSON.stringify({
          'just-ended': yesterday,
          'gpt-official': toSeconds(new Date(2099, 0, 15, 18, 30, 0)),
        }),
      })
    )
  })

  it('ends a limited-time offer', async () => {
    const { put } = mockApi(
      {
        [PROMOTIONS_KEY]: JSON.stringify({
          'gpt-official': toSeconds(offerEnd),
        }),
      },
      officialPrice
    )
    const user = userEvent.setup()
    renderDialog()

    await user.click(
      await screen.findByRole('button', {
        name: 'Set limited-time offer for gpt-official',
      })
    )
    const editor = screen.getByRole('dialog', {
      name: 'Limited-time offer for gpt-official',
    })
    await user.click(within(editor).getByRole('button', { name: 'End offer' }))

    await waitFor(() =>
      expect(put).toHaveBeenCalledWith('/api/option/', {
        key: PROMOTIONS_KEY,
        value: '{}',
      })
    )
  })

  it('asks for a future end before saving a new offer', async () => {
    const { put } = mockApi({}, officialPrice)
    const user = userEvent.setup()
    renderDialog()

    await user.click(
      await screen.findByRole('button', {
        name: 'Set limited-time offer for gpt-official',
      })
    )
    const editor = screen.getByRole('dialog', {
      name: 'Limited-time offer for gpt-official',
    })
    expect(
      within(editor).queryByRole('button', { name: 'End offer' })
    ).not.toBeInTheDocument()
    await user.click(within(editor).getByRole('button', { name: 'Save' }))

    expect(within(editor).getByRole('alert')).toHaveTextContent(
      'Choose a time in the future'
    )
    expect(put).not.toHaveBeenCalled()
  })
})
