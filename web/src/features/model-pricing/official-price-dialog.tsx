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
import { zodResolver } from '@hookform/resolvers/zod'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useId, useMemo } from 'react'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import { Combobox } from '@/components/ui/combobox'
import {
  Form,
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { ToggleGroup, ToggleGroupItem } from '@/components/ui/toggle-group'
import { PriceInput } from '@/features/system-settings/models/model-pricing-inputs'
import { handleServerError } from '@/lib/handle-server-error'

import {
  invalidateModelReferencePricing,
  updateModelReferencePricing,
  type ModelReferencePricing,
} from './api'
import {
  createOfficialPriceFormSchema,
  getOfficialPriceAliasTargets,
  officialPriceFormValues,
  officialPriceFromForm,
  type OfficialPriceFormValues,
} from './official-price'
import { PricingCurrencySelector } from './pricing-currency-selector'
import { usePricingCurrency } from './use-pricing-currency'

type OfficialPriceDialogProps = {
  open: boolean
  onOpenChange: (open: boolean) => void
  modelName: string
  references?: ModelReferencePricing
}

const TOKEN_FIELDS = [
  { name: 'input', labelKey: 'Input price', placeholder: '2.5' },
  { name: 'output', labelKey: 'Output price', placeholder: '10' },
  { name: 'cacheRead', labelKey: 'Cache read price', placeholder: '0.25' },
] as const

/** Edit a model's official price or link it to another model's price. */
export function OfficialPriceDialog(props: OfficialPriceDialogProps) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const formId = useId()
  const { siteCurrency, currency } = usePricingCurrency()
  const price = props.references?.[props.modelName]
  const { options: aliasTargets, inUse } = useMemo(
    () =>
      getOfficialPriceAliasTargets(
        props.open ? props.references : undefined,
        props.modelName
      ),
    [props.open, props.references, props.modelName]
  )
  const resolver = useMemo(
    () => zodResolver(createOfficialPriceFormSchema(aliasTargets)),
    [aliasTargets]
  )
  const initialValues = useMemo(() => officialPriceFormValues(price), [price])
  const form = useForm<OfficialPriceFormValues>({
    resolver,
    values: initialValues,
  })
  const mode = form.watch('mode')
  const aliasUnavailable = mode === 'alias' && aliasTargets.length === 0

  const close = () => {
    form.reset(initialValues)
    props.onOpenChange(false)
  }
  const save = useMutation({
    mutationFn: (values: OfficialPriceFormValues) =>
      updateModelReferencePricing({
        set: { [props.modelName]: officialPriceFromForm(values) },
      }),
    onSuccess: async () => {
      toast.success(t('Official price saved'))
      close()
      await invalidateModelReferencePricing(queryClient)
    },
    onError: (error) =>
      handleServerError(error, t('Failed to save official reference prices')),
  })

  return (
    <Dialog
      open={props.open}
      onOpenChange={(open) => {
        if (!open && !save.isPending) close()
      }}
      title={t('Official price of {{model}}', { model: props.modelName })}
      description={t(
        'The model square compares the site price with it to show a discount badge. It does not affect billing.'
      )}
      contentClassName='sm:max-w-lg'
      footer={
        <>
          <Button
            type='button'
            variant='outline'
            disabled={save.isPending}
            onClick={close}
          >
            {t('Cancel')}
          </Button>
          <Button
            type='submit'
            form={formId}
            disabled={save.isPending || aliasUnavailable}
          >
            {save.isPending ? t('Saving...') : t('Save')}
          </Button>
        </>
      }
    >
      <Form {...form}>
        <form
          id={formId}
          className='flex flex-col gap-4'
          autoComplete='off'
          onSubmit={form.handleSubmit((values) => save.mutate(values))}
        >
          {price?.billing_mode === 'tiered_expr' && (
            <p className='text-muted-foreground text-sm'>
              {t(
                'The current official price cannot be edited here. Saving replaces it.'
              )}
            </p>
          )}
          <FormField
            control={form.control}
            name='mode'
            render={({ field }) => (
              <ToggleGroup
                value={[field.value]}
                onValueChange={(values) => {
                  if (values[0]) field.onChange(values[0])
                }}
                variant='outline'
                size='sm'
                className='*:aria-pressed:bg-primary *:aria-pressed:text-primary-foreground grid w-full grid-cols-3 items-stretch *:h-auto *:min-h-8 *:whitespace-normal'
                aria-label={t('Pricing Type')}
              >
                <ToggleGroupItem value='token'>
                  {t('Token-based')}
                </ToggleGroupItem>
                <ToggleGroupItem value='request'>
                  {t('Per Request')}
                </ToggleGroupItem>
                <ToggleGroupItem value='alias'>
                  {t('Use another model')}
                </ToggleGroupItem>
              </ToggleGroup>
            )}
          />
          {mode === 'alias' && (
            <FormField
              control={form.control}
              name='aliasOf'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('Model with an official price')}</FormLabel>
                  <FormControl>
                    <Combobox
                      ref={field.ref}
                      aria-label={t('Model with an official price')}
                      options={aliasTargets}
                      value={field.value}
                      onValueChange={field.onChange}
                      onBlur={field.onBlur}
                      placeholder={t('Select model')}
                      disabled={aliasUnavailable}
                    />
                  </FormControl>
                  {aliasUnavailable && (
                    <FormDescription>
                      {inUse
                        ? t(
                            'Other models use this price. Change their references first.'
                          )
                        : t('Set an official price on another model first.')}
                    </FormDescription>
                  )}
                  <FormMessage />
                </FormItem>
              )}
            />
          )}
          {mode !== 'alias' && (
            <PricingCurrencySelector siteCurrency={siteCurrency} />
          )}
          {mode === 'token' &&
            TOKEN_FIELDS.map((item) => (
              <FormField
                key={item.name}
                control={form.control}
                name={item.name}
                render={({ field, fieldState }) => (
                  <FormItem>
                    <FormLabel>{t(item.labelKey)}</FormLabel>
                    <FormControl>
                      <PriceInput
                        currency={currency}
                        value={field.value}
                        placeholder={item.placeholder}
                        aria-invalid={Boolean(fieldState.error)}
                        onChange={field.onChange}
                      />
                    </FormControl>
                    {item.name === 'cacheRead' && (
                      <FormDescription>{t('Optional')}</FormDescription>
                    )}
                    <FormMessage />
                  </FormItem>
                )}
              />
            ))}
          {mode === 'request' && (
            <FormField
              control={form.control}
              name='request'
              render={({ field, fieldState }) => (
                <FormItem>
                  <FormLabel>{t('Price per request')}</FormLabel>
                  <FormControl>
                    <PriceInput
                      currency={currency}
                      value={field.value}
                      placeholder='0.04'
                      unitLabel={t('per request')}
                      aria-invalid={Boolean(fieldState.error)}
                      onChange={field.onChange}
                    />
                  </FormControl>
                  <FormMessage />
                </FormItem>
              )}
            />
          )}
        </form>
      </Form>
    </Dialog>
  )
}
