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
  skipToken,
  useIsMutating,
  useMutation,
  useQuery,
  useQueryClient,
} from '@tanstack/react-query'
import {
  AlertTriangle,
  BadgePercent,
  CheckSquare,
  RefreshCcw,
} from 'lucide-react'
import { useCallback, useEffect, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ErrorState } from '@/components/error-state'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { ButtonGroup } from '@/components/ui/button-group'
import {
  buildPricingChanges,
  getModelPricing,
  saveModelPricing,
  invalidateModelPricing,
  invalidateModelReferencePricing,
  updateModelReferencePricing,
  type ModelPricingConfig,
  type ModelPricingChange,
  type ModelReferencePricing,
} from '@/features/model-pricing/api'
import {
  getSitePricingCurrency,
  isValidPricingCurrency,
} from '@/features/model-pricing/currency'
import { applyPriceSyncSelections } from '@/features/model-pricing/pricing'
import { handleServerError } from '@/lib/handle-server-error'
import {
  requireServerSuccess,
  createServerError,
  getServerErrorMessage,
} from '@/lib/server-error-message'
import { useAuthStore } from '@/stores/auth-store'
import { useSystemConfigStore } from '@/stores/system-config-store'

import { fetchUpstreamRatios, getUpstreamChannels } from '../api'
import type {
  DifferencesMap,
  PricingSyncModels,
  PricingSyncValues,
  UpstreamChannel,
  UpstreamConfig,
} from '../types'
import { ChannelSelectorDialog } from './channel-selector-dialog'
import {
  ConflictConfirmDialog,
  type ConflictItem,
} from './conflict-confirm-dialog'
import {
  DEFAULT_ENDPOINT,
  MODELS_DEV_PRESET_ENDPOINT,
  MODELS_DEV_PRESET_ID,
  OFFICIAL_CHANNEL_ENDPOINT,
  OFFICIAL_CHANNEL_ID,
  OPENROUTER_CHANNEL_TYPE,
  OPENROUTER_ENDPOINT,
} from './constants'
import { PriceAdjustmentSelect } from './price-adjustment-select'
import {
  adjustSyncPrice,
  type PriceAdjustment,
} from './upstream-price-adjustment'
import {
  describeSyncPrice,
  getSyncExpressionPricing,
  getUpstreamDisplayName,
  isOfficialPriceSource,
  referencePriceFromSync,
  type PricingSourceSelection,
} from './upstream-ratio-sync-helpers'
import { UpstreamRatioSyncTable } from './upstream-ratio-sync-table'

function getDefaultEndpointForChannel(channel: UpstreamChannel): string {
  if (channel.id === MODELS_DEV_PRESET_ID) return MODELS_DEV_PRESET_ENDPOINT
  if (channel.id === OFFICIAL_CHANNEL_ID) return OFFICIAL_CHANNEL_ENDPOINT
  if (channel.type === OPENROUTER_CHANNEL_TYPE) return OPENROUTER_ENDPOINT
  return DEFAULT_ENDPOINT
}

type SyncPreview = {
  conflicts: ConflictItem[]
  changes: ModelPricingChange[]
  resolutions: Record<string, PricingSyncValues>
  /** Unadjusted source quotes, saved as official prices when chosen. */
  references: ModelReferencePricing
  exchangeRateSummary?: string
}

export function UpstreamRatioSync() {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const currencyConfig = useSystemConfigStore((state) => state.config.currency)
  const currency = useMemo(
    () => getSitePricingCurrency(currencyConfig),
    [currencyConfig]
  )
  const rate = isValidPricingCurrency(currency) ? currency.exchangeRate : null
  const [pricingBaseline, setPricingBaseline] =
    useState<ModelPricingConfig | null>(null)
  const [channelDialogOpen, setChannelDialogOpen] = useState(false)
  const [conflictDialogOpen, setConflictDialogOpen] = useState(false)
  const [selectedChannelIds, setSelectedChannelIds] = useState<number[]>([])
  const [channelEndpoints, setChannelEndpoints] = useState<
    Record<number, string>
  >({})
  const [differences, setDifferences] = useState<DifferencesMap>({})
  const [prices, setPrices] = useState<PricingSyncModels>({})
  const [selections, setSelections] = useState<
    Record<string, { source: string; adjustment: PriceAdjustment }>
  >({})
  const selectablePrices = useMemo(
    () =>
      Object.fromEntries(
        Object.entries(prices).map(([model, row]) => [
          model,
          row.reference_only
            ? { ...row, upstreams: { ...row.reference_only, ...row.upstreams } }
            : row,
        ])
      ),
    [prices]
  )
  const hasReferenceOnlySelection = Object.entries(selections).some(
    ([model, { source }]) => Boolean(prices[model]?.reference_only?.[source])
  )
  const selectedSources = useMemo(
    () =>
      Object.fromEntries(
        Object.entries(selections).map(([model, entry]) => [
          model,
          entry.source,
        ])
      ),
    [selections]
  )
  const adjustments = useMemo(
    () =>
      Object.fromEntries(
        Object.entries(selections).map(([model, entry]) => [
          model,
          entry.adjustment,
        ])
      ),
    [selections]
  )
  const [preview, setPreview] = useState<SyncPreview | null>(null)
  const [recordReference, setRecordReference] = useState(false)
  // Closing the sync dialog unmounts this panel. Keep failed quotes in the
  // active login's in-memory cache so either sync entry point can retry them.
  const sessionId = useAuthStore((state) => state.auth.session?.sid)
  const referenceImportKey = ['official-price-import', sessionId] as const
  const { data: unsavedReferences = {} } = useQuery<ModelReferencePricing>({
    queryKey: referenceImportKey,
    queryFn: skipToken,
    initialData: {},
    gcTime: Infinity,
  })
  const savingReferences =
    useIsMutating({ mutationKey: referenceImportKey }) > 0
  const [loadingBaseline, setLoadingBaseline] = useState(false)
  const { data: channelsData } = useQuery({
    queryKey: ['upstream-channels'],
    queryFn: async () => requireServerSuccess(await getUpstreamChannels()),
    enabled: channelDialogOpen,
  })
  const channels = useMemo(() => channelsData?.data ?? [], [channelsData?.data])
  useEffect(() => {
    if (!channels.length) return
    setChannelEndpoints((previous) => {
      const next = { ...previous }
      for (const channel of channels) {
        next[channel.id] ??= getDefaultEndpointForChannel(channel)
      }
      return next
    })
  }, [channels])
  const adjustedPrices = useMemo(
    () =>
      Object.fromEntries(
        Object.entries(selections)
          .filter(([model, { source }]) => prices[model]?.upstreams[source])
          .map(([model, entry]) => [
            model,
            adjustSyncPrice(
              prices[model]?.upstreams[entry.source] ?? {},
              entry.adjustment,
              rate
            ),
          ])
      ),
    [selections, prices, rate]
  )
  const hasAdjustmentErrors = Object.values(adjustedPrices).some(
    (result) => result.error
  )
  const adjustedCount = Object.values(selections).filter(
    (entry) => entry.adjustment !== 'keep'
  ).length
  const fetchMutation = useMutation({
    mutationFn: async (request: Parameters<typeof fetchUpstreamRatios>[0]) => {
      const response = await fetchUpstreamRatios(request)
      if (!response.success || !response.data?.prices) {
        throw createServerError(response, t('Failed to fetch upstream prices'))
      }
      const results = response.data.test_results
      if (
        results.length &&
        results.every((result) => result.status === 'error')
      ) {
        throw new Error(
          results
            .map(
              (result) =>
                `${getUpstreamDisplayName(result.name, t)}: ${result.error}`
            )
            .join(', ')
        )
      }
      return response
    },
    onMutate: () => {
      setPrices({})
      setDifferences({})
      setSelections({})
    },
    onSuccess: (response) => {
      const errors = response.data.test_results.filter(
        (result) => result.status === 'error'
      )
      if (errors.length) {
        toast.warning(
          t('Some channels failed: {{errorMsg}}', {
            errorMsg: errors
              .map(
                (result) =>
                  `${getUpstreamDisplayName(result.name, t)}: ${result.error}`
              )
              .join(', '),
          })
        )
      }
      setDifferences(response.data.differences)
      setPrices(response.data.prices)
      if (!Object.keys(response.data.prices).length) {
        toast.success(t('No price differences found'))
      }
    },
    onError: (error: Error) =>
      handleServerError(error, t('Failed to fetch upstream prices')),
  })
  const referenceMutation = useMutation({
    mutationKey: referenceImportKey,
    scope: { id: 'official-price-import' },
    mutationFn: (batch: {
      references: ModelReferencePricing
      sitePricesSaved?: boolean
    }) => updateModelReferencePricing({ set: batch.references }),
    onSuccess: async (_, batch) => {
      // A newer successful import also resolves a previous failure for that model.
      queryClient.setQueryData<ModelReferencePricing>(
        referenceImportKey,
        (previous) =>
          previous &&
          Object.fromEntries(
            Object.entries(previous).filter(
              ([name]) => !Object.hasOwn(batch.references, name)
            )
          )
      )
      toast.success(
        batch.sitePricesSaved
          ? t('Prices synced successfully')
          : t('Saved official reference prices for {{count}} models', {
              count: Object.keys(batch.references).length,
            })
      )
      try {
        await invalidateModelReferencePricing(queryClient)
      } catch (error) {
        handleServerError(error, t('Failed to load official reference prices'))
      }
    },
    onError: (error, batch) => {
      queryClient.setQueryData<ModelReferencePricing>(
        referenceImportKey,
        (previous) => previous && { ...previous, ...batch.references }
      )
      const fallback = t('Failed to save official reference prices')
      handleServerError(
        error,
        fallback,
        batch.sitePricesSaved
          ? {
              title: t(
                'Site prices saved. Official reference prices could not be saved.'
              ),
              description: getServerErrorMessage(error, fallback),
            }
          : undefined
      )
    },
  })
  const syncMutation = useMutation({
    mutationFn: (confirmed: SyncPreview & { recordReference: boolean }) =>
      saveModelPricing(confirmed.changes),
    onSuccess: async (_, confirmed) => {
      setPrices((previous) =>
        Object.fromEntries(
          Object.entries(previous).map(([name, row]) => [
            name,
            { ...row, current: confirmed.resolutions[name] ?? row.current },
          ])
        )
      )
      setSelections({})
      setConflictDialogOpen(false)
      setPricingBaseline(null)
      if (
        confirmed.recordReference &&
        Object.keys(confirmed.references).length
      ) {
        referenceMutation.mutate({
          references: confirmed.references,
          sitePricesSaved: true,
        })
      } else {
        toast.success(t('Prices synced successfully'))
      }
      try {
        await invalidateModelPricing(queryClient)
        setPricingBaseline(await getModelPricing())
      } catch (error) {
        handleServerError(error, t('Reload pricing'))
      }
    },
    onError: (error: Error) =>
      handleServerError(error, t('Failed to sync prices')),
  })
  const handleConfirmChannelSelection = async (selectedIds: number[]) => {
    const selected = channels.filter((channel) =>
      selectedIds.includes(channel.id)
    )
    if (!selected.length) {
      toast.warning(t('Please select at least one channel'))
      return
    }
    const upstreams: UpstreamConfig[] = selected.map((channel) => ({
      id: channel.id,
      name: channel.name,
      base_url: channel.base_url,
      endpoint:
        channelEndpoints[channel.id] || getDefaultEndpointForChannel(channel),
    }))
    setLoadingBaseline(true)
    setPrices({})
    setDifferences({})
    fetchMutation.reset()
    setPricingBaseline(null)
    setSelections({})
    syncMutation.reset()
    try {
      setPricingBaseline(await getModelPricing())
      fetchMutation.mutate({
        upstreams,
        timeout: 10,
        include_unchanged: true,
        include_reference_prices: true,
      })
    } catch (error) {
      handleServerError(error, t('Failed to load model pricing'))
    } finally {
      setLoadingBaseline(false)
    }
  }
  const handleSelectPrices = useCallback(
    (selected: PricingSourceSelection[]) => {
      setSelections((previous) => {
        const next = { ...previous }
        for (const entry of selected) {
          if (!selectablePrices[entry.model]?.upstreams[entry.source]) continue
          if (next[entry.model]?.source === entry.source) continue
          next[entry.model] = { source: entry.source, adjustment: 'keep' }
        }
        return next
      })
    },
    [selectablePrices]
  )
  const handleUnselectPrices = useCallback((models: string[]) => {
    setSelections((previous) => {
      const next = { ...previous }
      for (const model of models) delete next[model]
      return next
    })
  }, [])
  const handleAdjustPrices = useCallback(
    (models: string[], adjustment: PriceAdjustment) => {
      setSelections((previous) => {
        const next = { ...previous }
        for (const model of models) {
          if (next[model]) next[model] = { ...next[model], adjustment }
        }
        return next
      })
    },
    []
  )
  const buildReferences = () => {
    const references: ModelReferencePricing = {}
    for (const [model, entry] of Object.entries(selections)) {
      const quote = selectablePrices[model]?.upstreams[entry.source]
      const reference = quote && referencePriceFromSync(quote, entry.source)
      if (reference) references[model] = reference
    }
    return references
  }
  const handleSaveReferences = () => {
    const references = buildReferences()
    const skipped = Object.values(selections).some(
      (entry) => !isOfficialPriceSource(entry.source)
    )
    if (skipped) {
      toast.warning(
        t(
          'Official prices can only be imported from the official pricing presets'
        )
      )
    }
    if (!Object.keys(references).length) {
      if (!skipped) {
        toast.warning(t('The selected sources have no comparable prices'))
      }
      return
    }
    referenceMutation.mutate({ references })
  }
  const handleApplySync = () => {
    if (!pricingBaseline || hasAdjustmentErrors || hasReferenceOnlySelection) {
      return
    }
    const resolutions: Record<string, PricingSyncValues> = {}
    const conflicts: ConflictItem[] = []
    for (const [model, entry] of Object.entries(selections)) {
      const selected = adjustedPrices[model]?.values
      const row = prices[model]
      if (!row || !selected) return
      resolutions[model] = selected
      let adjustment = t('Keep source price')
      if (entry.adjustment === 'divide') {
        adjustment = t('Divide by exchange rate (÷ {{rate}})', {
          rate: String(rate),
        })
      }
      if (entry.adjustment === 'multiply') {
        adjustment = t('Multiply by exchange rate (× {{rate}})', {
          rate: String(rate),
        })
      }
      conflicts.push({
        model,
        channel: getUpstreamDisplayName(entry.source, t),
        current: describeSyncPrice(row.current, t),
        newVal: describeSyncPrice(selected, t),
        adjustment,
        siteVal:
          isValidPricingCurrency(currency) &&
          (selected.billing_mode !== 'tiered_expr' ||
            getSyncExpressionPricing(String(selected.billing_expr), t))
            ? describeSyncPrice(selected, t, currency)
            : undefined,
      })
    }
    try {
      const after = applyPriceSyncSelections(
        pricingBaseline.options,
        resolutions
      )
      // Freeze the exact save payload and its preview together. Changes to the
      // site exchange rate while this dialog is open cannot change the charge.
      setRecordReference(
        Object.values(selections).every((entry) =>
          isOfficialPriceSource(entry.source)
        )
      )
      setPreview({
        conflicts,
        resolutions,
        references: buildReferences(),
        changes: buildPricingChanges(
          pricingBaseline,
          pricingBaseline.options,
          after
        ),
        exchangeRateSummary: isValidPricingCurrency(currency)
          ? t('Current exchange rate: 1 USD = {{rate}} {{currency}}', {
              rate: String(rate),
              currency: currency.label,
            })
          : undefined,
      })
      syncMutation.reset()
      setConflictDialogOpen(true)
    } catch (error) {
      handleServerError(error, t('Failed to sync prices'))
    }
  }
  const isLoading =
    loadingBaseline ||
    fetchMutation.isPending ||
    syncMutation.isPending ||
    savingReferences
  const selectedModels = Object.keys(selections)
  const unsavedModels = Object.keys(unsavedReferences)
  const batchAdjustmentDisabled =
    isLoading ||
    hasReferenceOnlySelection ||
    selectedModels.length === 0 ||
    rate === null
  return (
    <div className='flex h-full min-h-0 flex-col gap-3'>
      {unsavedModels.length > 0 && (
        <Alert className='shrink-0'>
          <AlertTriangle aria-hidden='true' />
          <AlertTitle>{t('Unsaved official reference prices')}</AlertTitle>
          <AlertDescription className='flex min-w-0 flex-wrap items-center justify-between gap-2'>
            <span className='max-h-16 min-w-0 flex-1 basis-48 overflow-y-auto font-mono text-xs wrap-anywhere'>
              {unsavedModels.join(', ')}
            </span>
            <div className='flex flex-wrap gap-1.5'>
              <Button
                variant='outline'
                size='sm'
                disabled={isLoading}
                onClick={() =>
                  referenceMutation.mutate({ references: unsavedReferences })
                }
              >
                {t('Retry official prices')}
              </Button>
              <Button
                variant='ghost'
                size='sm'
                disabled={isLoading}
                onClick={() => queryClient.setQueryData(referenceImportKey, {})}
              >
                {t('Dismiss retry')}
              </Button>
            </div>
          </AlertDescription>
        </Alert>
      )}
      <div className='flex shrink-0 flex-wrap items-center gap-2'>
        <PriceAdjustmentSelect
          value={null}
          currency={currency}
          label={t('Set selected prices')}
          disabled={
            isLoading ||
            hasReferenceOnlySelection ||
            !Object.keys(selections).length
          }
          onChange={(mode) => handleAdjustPrices(Object.keys(selections), mode)}
        />
        <span className='text-muted-foreground text-xs'>
          {isValidPricingCurrency(currency)
            ? t('Current exchange rate: 1 USD = {{rate}} {{currency}}', {
                rate: String(rate),
                currency: currency.label,
              })
            : t('A valid site exchange rate is required.')}
        </span>
      </div>
      <div className='min-h-0 flex-1'>
        {fetchMutation.isError ? (
          <ErrorState
            description={fetchMutation.error.message}
            action={
              <Button
                variant='outline'
                onClick={() =>
                  void handleConfirmChannelSelection(selectedChannelIds)
                }
              >
                {t('Retry')}
              </Button>
            }
          />
        ) : (
          <UpstreamRatioSyncTable
            toolbar={
              <Button
                variant='outline'
                onClick={() => setChannelDialogOpen(true)}
                disabled={isLoading}
              >
                <RefreshCcw className='size-4' aria-hidden />
                {t('Select price sources')}
              </Button>
            }
            prices={selectablePrices}
            differences={differences}
            selectedSources={selectedSources}
            adjustments={adjustments}
            adjustedPrices={adjustedPrices}
            currency={currency}
            onAdjustPrices={handleAdjustPrices}
            isDisabled={isLoading}
            isSyncing={fetchMutation.isPending || loadingBaseline}
            onSelectPrices={handleSelectPrices}
            onUnselectPrices={handleUnselectPrices}
          />
        )}
      </div>
      <div className='flex shrink-0 flex-wrap items-center justify-between gap-2 border-t pt-3'>
        <div className='flex flex-wrap items-center gap-2'>
          <span className='text-muted-foreground text-sm' role='status'>
            {t('{{count}} selected models', {
              count: Object.keys(selectedSources).length,
            })}
          </span>
          {adjustedCount > 0 && (
            <span className='text-muted-foreground text-sm'>
              {t('Exchange rate adjustments: {{count}}', {
                count: adjustedCount,
              })}
            </span>
          )}
          <ButtonGroup aria-label={t('Set selected prices')}>
            <Button
              type='button'
              variant='outline'
              size='sm'
              className='tabular-nums'
              disabled={batchAdjustmentDisabled}
              aria-label={t('Multiply by exchange rate (× {{rate}})', {
                rate: String(rate ?? '—'),
              })}
              title={t('Multiply by exchange rate (× {{rate}})', {
                rate: String(rate ?? '—'),
              })}
              onClick={() => handleAdjustPrices(selectedModels, 'multiply')}
            >
              × {rate ?? '—'}
            </Button>
            <Button
              type='button'
              variant='outline'
              size='sm'
              className='tabular-nums'
              disabled={batchAdjustmentDisabled}
              aria-label={t('Divide by exchange rate (÷ {{rate}})', {
                rate: String(rate ?? '—'),
              })}
              title={t('Divide by exchange rate (÷ {{rate}})', {
                rate: String(rate ?? '—'),
              })}
              onClick={() => handleAdjustPrices(selectedModels, 'divide')}
            >
              ÷ {rate ?? '—'}
            </Button>
          </ButtonGroup>
          {Object.keys(selectedSources).length > 0 && (
            <Button
              variant='ghost'
              size='sm'
              disabled={isLoading}
              onClick={() => setSelections({})}
            >
              {t('Clear selection')}
            </Button>
          )}
        </div>
        <div className='flex flex-wrap items-center gap-2'>
          <Button
            variant='outline'
            onClick={handleSaveReferences}
            disabled={!Object.keys(selectedSources).length || isLoading}
            title={t(
              'Save the selected source prices as official reference prices without changing site prices'
            )}
          >
            <BadgePercent className='size-4' aria-hidden />
            {t('Save as official prices only')}
          </Button>
          <Button
            onClick={handleApplySync}
            disabled={
              !pricingBaseline ||
              !Object.keys(selectedSources).length ||
              hasReferenceOnlySelection ||
              hasAdjustmentErrors ||
              isLoading
            }
          >
            <CheckSquare className='size-4' aria-hidden />
            {t('Apply Sync')}
          </Button>
        </div>
      </div>
      <ChannelSelectorDialog
        open={channelDialogOpen}
        onOpenChange={setChannelDialogOpen}
        channels={channels}
        selectedChannelIds={selectedChannelIds}
        onSelectedChannelIdsChange={setSelectedChannelIds}
        channelEndpoints={channelEndpoints}
        onChannelEndpointsChange={setChannelEndpoints}
        onConfirm={handleConfirmChannelSelection}
      />
      <ConflictConfirmDialog
        open={conflictDialogOpen}
        onOpenChange={(open) => {
          if (!syncMutation.isPending) setConflictDialogOpen(open)
        }}
        conflicts={preview?.conflicts ?? []}
        exchangeRateSummary={preview?.exchangeRateSummary}
        recordReference={recordReference}
        onRecordReferenceChange={
          preview &&
          Object.keys(preview.references).length === preview.conflicts.length &&
          preview.conflicts.length > 0
            ? setRecordReference
            : undefined
        }
        onConfirm={() => {
          if (preview) syncMutation.mutate({ ...preview, recordReference })
        }}
        isLoading={syncMutation.isPending}
        error={syncMutation.error?.message}
        onReload={() => {
          setConflictDialogOpen(false)
          setSelections({})
          setPrices({})
          setDifferences({})
          setPricingBaseline(null)
          syncMutation.reset()
          setChannelDialogOpen(true)
        }}
      />
    </div>
  )
}
