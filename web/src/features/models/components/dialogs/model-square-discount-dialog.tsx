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
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { ArrowRight, Pencil, RefreshCw, Timer, Trash2 } from 'lucide-react'
import { useEffect, useId, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { StaticDataTable } from '@/components/data-table'
import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import { Combobox } from '@/components/ui/combobox'
import { FieldSet } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'
import {
  getModelReferencePricing,
  invalidateModelReferencePricing,
  MODEL_REFERENCE_PRICING_QUERY_KEY,
  refreshModelReferencePricing,
  updateModelReferencePricing,
  type ModelReferencePrice,
  type ModelReferencePricingRefresh,
  type ModelReferencePreview,
} from '@/features/model-pricing/api'
import { getOfficialPriceAliasTargets } from '@/features/model-pricing/official-price'
import { OfficialPriceDialog } from '@/features/model-pricing/official-price-dialog'
import { updateSystemOption } from '@/features/system-settings/api'
import {
  getOptionValue,
  useSystemOptions,
} from '@/features/system-settings/hooks/use-system-options'
import {
  describeSyncPrice,
  getUpstreamDisplayName,
  isOfficialPriceSource,
} from '@/features/system-settings/models/upstream-ratio-sync-helpers'
import type { UpdateOptionRequest } from '@/features/system-settings/types'
import { toIntlLocale } from '@/i18n/languages'
import { formatPercent, formatTimestampToDate } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'
import { requireServerSuccess } from '@/lib/server-error-message'

import { getModelSquareUsage } from '../../api'
import { modelsQueryKeys, readPromotionEndsAt } from '../../lib'
import { ModelPromotionDialog } from './model-promotion-dialog'

const ENABLED_KEY = 'model_square_setting.discount_badge_enabled'
const THRESHOLD_KEY = 'model_square_setting.discount_badge_threshold'
const AUTO_REFRESH_KEY = 'model_square_setting.official_price_auto_refresh'

const DEFAULT_SETTINGS = {
  [ENABLED_KEY]: false,
  [THRESHOLD_KEY]: 0.95,
  [AUTO_REFRESH_KEY]: false,
}

type DiscountSettings = typeof DEFAULT_SETTINGS
type ReferenceRow = {
  model: string
  price?: ModelReferencePrice
  target: string
  effectivePrice?: ModelReferencePrice
  preview?: ModelReferencePreview
}

const USAGE_DAYS = 7

type ModelSquareDiscountDialogProps = {
  open: boolean
  onOpenChange: (open: boolean) => void
}

/** Lets the root admin show official price discount badges on the model square. */
export function ModelSquareDiscountDialog(
  props: ModelSquareDiscountDialogProps
) {
  const { t, i18n } = useTranslation()
  const queryClient = useQueryClient()
  const switchId = useId()
  const thresholdId = useId()
  const autoRefreshId = useId()
  const optionsQuery = useSystemOptions(props.open)
  const [draft, setDraft] = useState<DiscountSettings | null>(null)
  const [thresholdInput, setThresholdInput] = useState<string | null>(null)
  const [aliasModel, setAliasModel] = useState('')
  const [aliasTarget, setAliasTarget] = useState('')
  const [pendingRemoval, setPendingRemoval] = useState<string | null>(null)
  const [editingModel, setEditingModel] = useState('')
  const [editOpen, setEditOpen] = useState(false)
  const [promotionModel, setPromotionModel] = useState('')
  const [promotionOpen, setPromotionOpen] = useState(false)
  const [, setLastDeadline] = useState(0)

  const saved = getOptionValue(optionsQuery.data?.data, DEFAULT_SETTINGS)
  const promotions = useMemo(
    () => readPromotionEndsAt(optionsQuery.data?.data),
    [optionsQuery.data]
  )
  const now = Date.now()
  const nextDeadline = Object.values(promotions).reduce(
    (next, end) => (end * 1000 > now ? Math.min(next, end * 1000) : next),
    Infinity
  )
  useEffect(() => {
    if (!props.open || !Number.isFinite(nextDeadline)) return
    const timer = window.setTimeout(
      () => setLastDeadline(Date.now()),
      Math.min(2_147_483_647, Math.max(0, nextDeadline - now))
    )
    return () => window.clearTimeout(timer)
  }, [props.open, nextDeadline, now])
  const settings = draft ?? saved
  const thresholdPercent =
    thresholdInput ?? String(Math.round(settings[THRESHOLD_KEY] * 100))
  const thresholdValue = Number(thresholdPercent)
  const thresholdValid =
    thresholdPercent.trim() !== '' &&
    Number.isFinite(thresholdValue) &&
    thresholdValue > 0 &&
    thresholdValue <= 100

  const referencesQuery = useQuery({
    queryKey: MODEL_REFERENCE_PRICING_QUERY_KEY,
    queryFn: getModelReferencePricing,
    enabled: props.open,
  })
  const usageQuery = useQuery({
    queryKey: modelsQueryKeys.squareUsage(USAGE_DAYS),
    queryFn: async () =>
      requireServerSuccess(await getModelSquareUsage(USAGE_DAYS)),
    enabled: props.open,
  })

  const references = referencesQuery.data?.references
  const previews = referencesQuery.data?.previews
  const rows = useMemo<ReferenceRow[]>(
    () =>
      [
        ...new Set([
          ...Object.keys(references ?? {}),
          ...Object.keys(previews ?? {}),
          ...Object.keys(promotions),
        ]),
      ]
        .map((model) => {
          const price = references?.[model]
          const preview = previews?.[model]
          const target = preview?.reference_model ?? price?.alias_of ?? model
          return {
            model,
            price,
            preview,
            target,
            effectivePrice: references?.[target],
          }
        })
        .sort((a, b) => a.model.localeCompare(b.model)),
    [references, previews, promotions]
  )
  const belowOfficial = new Set(
    (usageQuery.data?.data ?? [])
      .filter((row) => row.below_official_price)
      .map((row) => row.model_name)
  )
  const hasPresetPrices = rows.some(
    (row) =>
      !!row.price?.source &&
      !row.price.alias_of &&
      isOfficialPriceSource(row.price.source)
  )
  const { options: pricedModels } = useMemo(
    () => getOfficialPriceAliasTargets(references, aliasModel),
    [references, aliasModel]
  )
  const aliasCandidates = (usageQuery.data?.data ?? [])
    .filter((model) => !references?.[model.model_name])
    .map((model) => ({
      value: model.model_name,
      label: model.model_name,
      description: model.vendor_name,
    }))

  const handleOpenChange = (open: boolean) => {
    if (!open) {
      setDraft(null)
      setThresholdInput(null)
      setAliasModel('')
      setAliasTarget('')
    }
    props.onOpenChange(open)
  }

  const saveSettings = useMutation({
    mutationFn: async (changes: UpdateOptionRequest[]) => {
      for (const change of changes) {
        requireServerSuccess(await updateSystemOption(change))
      }
    },
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ['pricing'] })
      toast.success(t('Setting updated successfully'))
      handleOpenChange(false)
    },
    onError: (error) => handleServerError(error, t('Failed to update setting')),
    onSettled: () =>
      queryClient.invalidateQueries({ queryKey: ['system-options'] }),
  })

  const updateReferences = useMutation({
    mutationFn: updateModelReferencePricing,
    onSuccess: async () => {
      setAliasModel('')
      setAliasTarget('')
      setPendingRemoval(null)
      toast.success(t('Official reference prices updated'))
      await invalidateModelReferencePricing(queryClient)
    },
    onError: (error, request) => {
      handleServerError(error, t('Failed to save official reference prices'))
      if (request.review) void referencesQuery.refetch()
    },
  })

  const reportRefresh = (result: ModelReferencePricingRefresh) => {
    if (result.pending_review) {
      toast.warning(
        t('Official prices awaiting review: {{count}}', {
          count: result.pending_review,
        })
      )
    }
    const failed = result.failed_sources ?? []
    if (failed.length) {
      toast.error(
        t('Could not fetch {{sources}}', {
          sources: failed
            .map((source) => getUpstreamDisplayName(source, t))
            .join(', '),
        })
      )
    }
    if (result.updated + result.unchanged + result.not_quoted > 0) {
      toast.success(
        t(
          'Official prices refreshed: {{updated}} changed, {{unchanged}} unchanged, {{missing}} no longer listed',
          {
            updated: result.updated,
            unchanged: result.unchanged,
            missing: result.not_quoted,
          }
        )
      )
    }
  }

  const refreshPrices = useMutation({
    mutationFn: refreshModelReferencePricing,
    onSuccess: async (result) => {
      reportRefresh(result)
      await invalidateModelReferencePricing(queryClient)
    },
    onError: (error) =>
      handleServerError(error, t('Failed to refresh official prices')),
  })

  const handleSave = () => {
    const next = {
      ...settings,
      [THRESHOLD_KEY]: thresholdValue / 100,
    }
    const changes: UpdateOptionRequest[] = []
    if (next[ENABLED_KEY] !== saved[ENABLED_KEY]) {
      changes.push({ key: ENABLED_KEY, value: next[ENABLED_KEY] })
    }
    if (next[THRESHOLD_KEY] !== saved[THRESHOLD_KEY]) {
      changes.push({ key: THRESHOLD_KEY, value: String(next[THRESHOLD_KEY]) })
    }
    if (next[AUTO_REFRESH_KEY] !== saved[AUTO_REFRESH_KEY]) {
      changes.push({ key: AUTO_REFRESH_KEY, value: next[AUTO_REFRESH_KEY] })
    }
    saveSettings.mutate(changes)
  }

  const dirty =
    draft !== null ||
    (thresholdInput !== null && thresholdValue / 100 !== saved[THRESHOLD_KEY])

  return (
    <Dialog
      open={props.open}
      onOpenChange={handleOpenChange}
      title={t('Model square discount badges')}
      description={t(
        'Show how the displayed price compares with the official price. Group ratios and the recharge price are included.'
      )}
      contentClassName='sm:max-w-[min(72rem,calc(100vw-2rem))]'
      footer={
        <>
          <Button variant='outline' onClick={() => handleOpenChange(false)}>
            {t('Cancel')}
          </Button>
          <Button
            onClick={handleSave}
            disabled={
              !dirty ||
              !thresholdValid ||
              !optionsQuery.isSuccess ||
              saveSettings.isPending
            }
          >
            {t('Save')}
          </Button>
        </>
      }
    >
      <FieldSet disabled={!optionsQuery.isSuccess} className='min-w-0 gap-5'>
        <div className='flex items-start justify-between gap-4'>
          <Label
            htmlFor={switchId}
            className='flex-col items-start gap-1 leading-normal'
          >
            {t('Show discount badges')}
            <span className='text-muted-foreground text-xs font-normal'>
              {t('Only models with an official reference price show a badge.')}
            </span>
          </Label>
          <Switch
            id={switchId}
            checked={settings[ENABLED_KEY]}
            onCheckedChange={(checked) =>
              setDraft({ ...settings, [ENABLED_KEY]: checked })
            }
          />
        </div>
        <div className='flex flex-col gap-2'>
          <Label htmlFor={thresholdId}>
            {t('Show a badge at or below this share of the official price')}
          </Label>
          <div className='flex items-center gap-2'>
            <Input
              id={thresholdId}
              type='number'
              inputMode='decimal'
              min={1}
              max={100}
              step={1}
              value={thresholdPercent}
              aria-invalid={!thresholdValid}
              onChange={(event) => setThresholdInput(event.target.value)}
              className='w-28'
            />
            <span className='text-muted-foreground text-sm'>%</span>
          </div>
        </div>
        <div className='flex items-start justify-between gap-4'>
          <Label
            htmlFor={autoRefreshId}
            className='flex-col items-start gap-1 leading-normal'
          >
            {t('Refresh official prices daily')}
            <span className='text-muted-foreground text-xs font-normal'>
              {t(
                'Updates the prices imported from the official pricing presets. Manual prices and aliases are kept.'
              )}{' '}
              {t('Price changes over 50% require review.')}
            </span>
          </Label>
          <Switch
            id={autoRefreshId}
            checked={settings[AUTO_REFRESH_KEY]}
            onCheckedChange={(checked) =>
              setDraft({ ...settings, [AUTO_REFRESH_KEY]: checked })
            }
          />
        </div>
      </FieldSet>

      <section className='mt-6 flex min-w-0 flex-col gap-3'>
        <div className='flex items-start justify-between gap-4'>
          <div className='flex flex-col gap-1'>
            <h3 className='text-sm font-medium'>
              {t('Official reference prices')}
            </h3>
            <p className='text-muted-foreground text-xs'>
              {t(
                'Import them with Sync pricing. A renamed model can use the official price of another model.'
              )}
            </p>
          </div>
          <Button
            variant='outline'
            size='sm'
            disabled={!hasPresetPrices || refreshPrices.isPending}
            onClick={() => refreshPrices.mutate()}
          >
            <RefreshCw
              aria-hidden='true'
              className={refreshPrices.isPending ? 'animate-spin' : undefined}
            />
            {t('Refresh now')}
          </Button>
        </div>
        <div className='flex flex-wrap items-center gap-2'>
          <Combobox
            aria-label={t('Renamed model')}
            options={aliasCandidates}
            value={aliasModel}
            onValueChange={(value) => setAliasModel(value ?? '')}
            placeholder={t('Renamed model')}
            className='sm:w-60'
          />
          <ArrowRight
            aria-hidden='true'
            className='text-muted-foreground size-4'
          />
          <Combobox
            aria-label={t('Model with an official price')}
            options={pricedModels}
            value={aliasTarget}
            onValueChange={(value) => setAliasTarget(value ?? '')}
            placeholder={t('Model with an official price')}
            className='sm:w-60'
          />
          <Button
            variant='outline'
            disabled={
              !aliasCandidates.some((option) => option.value === aliasModel) ||
              !pricedModels.some((option) => option.value === aliasTarget) ||
              updateReferences.isPending
            }
            onClick={() =>
              updateReferences.mutate({
                set: { [aliasModel]: { alias_of: aliasTarget } },
              })
            }
          >
            {t('Add alias')}
          </Button>
        </div>
        <StaticDataTable
          className='max-h-[min(45dvh,30rem)] overflow-y-auto'
          tableClassName='text-sm'
          data={rows}
          getRowKey={(row) => row.model}
          empty={referencesQuery.isSuccess && rows.length === 0}
          emptyContent={t('No official reference prices yet.')}
          columns={[
            {
              id: 'model',
              header: t('Model'),
              cellClassName: 'font-mono text-xs',
              cell: (row) => row.model,
            },
            {
              id: 'price',
              header: t('Official price'),
              cell: (row) => {
                if (row.target !== row.model) {
                  return (
                    <span className='text-muted-foreground text-xs'>
                      {t('Same as {{model}}', { model: row.target })}
                    </span>
                  )
                }
                if (!row.price) return t('Unset price')
                const pending = row.price.pending
                return (
                  <div className='grid gap-2'>
                    <pre className='text-xs whitespace-pre-wrap'>
                      {describeSyncPrice(row.price, t)}
                    </pre>
                    {pending && (
                      <div className='grid gap-2 border-t pt-2'>
                        <strong className='text-xs'>
                          {t('New quote awaiting review')}
                        </strong>
                        <pre className='text-xs whitespace-pre-wrap'>
                          {describeSyncPrice(pending, t)}
                        </pre>
                        <div className='flex flex-wrap gap-1'>
                          <Button
                            size='sm'
                            variant='outline'
                            disabled={updateReferences.isPending}
                            onClick={() =>
                              updateReferences.mutate({
                                review: {
                                  model: row.model,
                                  quote: pending,
                                  accept: true,
                                },
                              })
                            }
                          >
                            {t('Accept new price')}
                          </Button>
                          <Button
                            size='sm'
                            variant='ghost'
                            disabled={updateReferences.isPending}
                            onClick={() =>
                              updateReferences.mutate({
                                review: {
                                  model: row.model,
                                  quote: pending,
                                  accept: false,
                                },
                              })
                            }
                          >
                            {t('Keep current price as manual')}
                          </Button>
                        </div>
                      </div>
                    )}
                  </div>
                )
              },
            },
            {
              id: 'baseRatio',
              header: t('Base price as a share of official price'),
              cellClassName: 'text-xs tabular-nums',
              cell: (row) =>
                row.preview?.base_ratio == null
                  ? '-'
                  : formatPercent(
                      row.preview.base_ratio * 100,
                      toIntlLocale(i18n.language)
                    ),
            },
            {
              id: 'source',
              header: t('Price source'),
              cellClassName: 'text-xs',
              cell: (row) => {
                if (!row.effectivePrice) return '-'
                const source = row.preview?.source ?? row.effectivePrice.source
                return source
                  ? getUpstreamDisplayName(source, t)
                  : t('Entered manually')
              },
            },
            {
              id: 'updated',
              header: t('Updated'),
              cellClassName: 'text-muted-foreground text-xs tabular-nums',
              cell: (row) =>
                formatTimestampToDate(row.effectivePrice?.updated_at),
            },
            {
              id: 'promotion',
              header: t('Offer ends'),
              cellClassName: 'text-xs tabular-nums',
              cell: (row) => {
                const endsAt = promotions[row.model]
                if (!endsAt) return '-'
                if (endsAt * 1000 > now) return formatTimestampToDate(endsAt)
                return (
                  <div className='grid gap-1'>
                    <span>
                      {t('Ended {{time}}', {
                        time: formatTimestampToDate(endsAt),
                      })}
                    </span>
                    {belowOfficial.has(row.model) && (
                      <span className='text-muted-foreground'>
                        {t('Base price still below official price')}
                      </span>
                    )}
                  </div>
                )
              },
            },
            {
              id: 'actions',
              header: <span className='sr-only'>{t('Actions')}</span>,
              cell: (row) => (
                <div className='flex justify-end gap-1'>
                  <Button
                    variant='ghost'
                    size='icon-sm'
                    aria-label={t('Set limited-time offer for {{model}}', {
                      model: row.model,
                    })}
                    disabled={!optionsQuery.isSuccess}
                    onClick={() => {
                      setPromotionModel(row.model)
                      setPromotionOpen(true)
                    }}
                  >
                    <Timer aria-hidden='true' />
                  </Button>
                  <Button
                    variant='ghost'
                    size='icon-sm'
                    aria-label={t('Edit official price of {{model}}', {
                      model: row.model,
                    })}
                    disabled={
                      updateReferences.isPending || !referencesQuery.isSuccess
                    }
                    onClick={() => {
                      setEditingModel(row.model)
                      setEditOpen(true)
                    }}
                  >
                    <Pencil aria-hidden='true' />
                  </Button>
                  <Button
                    variant='ghost'
                    size='icon-sm'
                    aria-label={t('Remove official price of {{model}}', {
                      model: row.model,
                    })}
                    disabled={!row.price || updateReferences.isPending}
                    onClick={() => setPendingRemoval(row.model)}
                  >
                    <Trash2 aria-hidden='true' />
                  </Button>
                </div>
              ),
            },
          ]}
        />
      </section>
      <ModelPromotionDialog
        open={promotionOpen}
        onOpenChange={setPromotionOpen}
        modelName={promotionModel}
        promotions={promotions}
      />
      <OfficialPriceDialog
        open={editOpen}
        onOpenChange={setEditOpen}
        modelName={editingModel}
        references={references}
      />
      <ConfirmDialog
        open={pendingRemoval !== null}
        onOpenChange={(open) => {
          if (!open) setPendingRemoval(null)
        }}
        title={t('Remove official reference price?')}
        desc={t(
          'The model loses its discount badge, and so do the models that use its official price.'
        )}
        confirmText={t('Remove')}
        destructive
        isLoading={updateReferences.isPending}
        handleConfirm={() => {
          if (pendingRemoval) {
            updateReferences.mutate({ delete: [pendingRemoval] })
          }
        }}
      />
    </Dialog>
  )
}
