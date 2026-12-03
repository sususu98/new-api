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
import { z } from 'zod'

import { formatPricingNumber } from '@/features/system-settings/models/pricing-format'
import { isOfficialPriceSource } from '@/features/system-settings/models/upstream-ratio-sync-helpers'

import type { ModelReferencePrice, ModelReferencePricing } from './api'

/** Aliases refer directly to a manual or preset price. A price in use must stay direct. */
export function getOfficialPriceAliasTargets(
  references: ModelReferencePricing | undefined,
  modelName: string
) {
  const entries = Object.entries(references ?? {})
  const inUse = entries.some(([, price]) => price.alias_of === modelName)
  if (inUse) return { inUse, options: [] }

  const options = entries
    .filter(
      ([name, price]) =>
        name !== modelName &&
        !price.alias_of &&
        (!price.source || isOfficialPriceSource(price.source))
    )
    .map(([name]) => ({ value: name, label: name }))
    .sort((a, b) => a.label.localeCompare(b.label))
  return { inUse, options }
}

/** Amounts are USD strings: token prices per 1M tokens, or per request. */
const officialPriceFields = z.object({
  mode: z.enum(['token', 'request', 'alias']),
  aliasOf: z.string(),
  input: z.string(),
  output: z.string(),
  cacheRead: z.string(),
  request: z.string(),
})

export type OfficialPriceFormValues = z.infer<typeof officialPriceFields>

export function createOfficialPriceFormSchema(
  targets: readonly { value: string }[]
) {
  return officialPriceFields.superRefine((values, ctx) => {
    if (values.mode === 'alias') {
      if (!targets.some((target) => target.value === values.aliasOf)) {
        ctx.addIssue({
          code: 'custom',
          path: ['aliasOf'],
          message: 'Select a model with an official price.',
        })
      }
      return
    }
    // Token prices are stored relative to the input price.
    const amount = values.mode === 'request' ? 'request' : 'input'
    const amountRaw = values[amount].trim()
    const amountValue = Number(amountRaw)
    if (
      amountRaw === '' ||
      !Number.isFinite(amountValue) ||
      !(amountValue > 0)
    ) {
      ctx.addIssue({
        code: 'custom',
        path: [amount],
        message: 'Enter a price greater than 0',
      })
    }
    if (values.mode === 'token') {
      const outputRaw = values.output.trim()
      if (outputRaw === '') {
        ctx.addIssue({
          code: 'custom',
          path: ['output'],
          message: 'Enter the output price',
        })
      } else {
        const outputValue = Number(outputRaw)
        if (!Number.isFinite(outputValue) || outputValue < 0) {
          ctx.addIssue({
            code: 'custom',
            path: ['output'],
            message: 'Enter a finite, non-negative price',
          })
        }
      }
      const cacheRaw = values.cacheRead.trim()
      if (cacheRaw !== '') {
        const cacheValue = Number(cacheRaw)
        if (!Number.isFinite(cacheValue) || cacheValue < 0) {
          ctx.addIssue({
            code: 'custom',
            path: ['cacheRead'],
            message: 'Enter a finite, non-negative price',
          })
        }
      }
    }
  })
}

/** Expression prices have no editable amounts and start with a blank token price. */
export function officialPriceFormValues(
  price?: ModelReferencePrice
): OfficialPriceFormValues {
  const values: OfficialPriceFormValues = {
    mode: 'token',
    aliasOf: '',
    input: '',
    output: '',
    cacheRead: '',
    request: '',
  }
  if (price?.alias_of) {
    return { ...values, mode: 'alias', aliasOf: price.alias_of }
  }
  if (!price || price.billing_mode === 'tiered_expr') return values
  if (typeof price.model_price === 'number') {
    return {
      ...values,
      mode: 'request',
      request: formatPricingNumber(price.model_price),
    }
  }
  if (typeof price.model_ratio !== 'number') return values
  const input = price.model_ratio * 2
  return {
    ...values,
    input: formatPricingNumber(input),
    output:
      typeof price.completion_ratio === 'number'
        ? formatPricingNumber(input * price.completion_ratio)
        : '',
    cacheRead:
      typeof price.cache_ratio === 'number'
        ? formatPricingNumber(input * price.cache_ratio)
        : '',
  }
}

/** Only the selected mode's fields are sent to the reference pricing API. */
export function officialPriceFromForm(
  values: OfficialPriceFormValues
): ModelReferencePrice {
  if (values.mode === 'alias') return { alias_of: values.aliasOf }
  if (values.mode === 'request') {
    return { model_price: Number(values.request) }
  }
  const input = Number(values.input)
  const price: ModelReferencePrice = {
    model_ratio: input / 2,
    completion_ratio: Number(values.output) / input,
  }
  if (values.cacheRead.trim() !== '') {
    price.cache_ratio = Number(values.cacheRead) / input
  }
  return price
}
