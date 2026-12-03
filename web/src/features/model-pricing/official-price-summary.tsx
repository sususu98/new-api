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
import { useQuery } from '@tanstack/react-query'
import { ChevronDown } from 'lucide-react'
import { useId, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from '@/components/ui/collapsible'
import {
  describeSyncPrice,
  getUpstreamDisplayName,
} from '@/features/system-settings/models/upstream-ratio-sync-helpers'
import { toIntlLocale } from '@/i18n/languages'
import { formatPercent, formatTimestampToDate } from '@/lib/format'

import {
  getModelReferencePricing,
  MODEL_REFERENCE_PRICING_QUERY_KEY,
  useCanEditModelPricing,
} from './api'
import { OfficialPriceDialog } from './official-price-dialog'

/** A model's official reference price in the pricing editor, with an edit action. */
export function OfficialPriceSummary(props: { modelName: string }) {
  const { t, i18n } = useTranslation()
  const headingId = useId()
  const canEdit = useCanEditModelPricing()
  const [dialogOpen, setDialogOpen] = useState(false)
  const modelName = props.modelName.trim()
  const query = useQuery({
    queryKey: MODEL_REFERENCE_PRICING_QUERY_KEY,
    queryFn: getModelReferencePricing,
    enabled: canEdit && Boolean(modelName),
  })
  if (!canEdit || !modelName) return null

  const references = query.data?.references
  const price = references?.[modelName]
  const preview = query.data?.previews[modelName]
  const target = preview?.reference_model ?? price?.alias_of ?? modelName
  const effectivePrice = references?.[target]
  const source = preview?.source ?? effectivePrice?.source
  let content = (
    <p className='text-muted-foreground text-xs'>
      {query.isError
        ? t('Failed to load official reference prices')
        : t('Loading...')}
    </p>
  )
  if (query.isSuccess && !effectivePrice) {
    content = (
      <p className='text-muted-foreground text-xs'>
        {t(
          'Not set. Models with an official price show a discount badge on the model square.'
        )}
      </p>
    )
  }
  if (effectivePrice || price?.alias_of) {
    content = (
      <>
        {target !== modelName && (
          <p className='text-sm wrap-anywhere'>
            {t('Same as {{model}}', { model: target })}
          </p>
        )}
        {effectivePrice && (
          <>
            <p className='font-mono text-xs leading-5 break-words whitespace-pre-wrap'>
              {describeSyncPrice(effectivePrice, t)}
            </p>
            {preview?.base_ratio != null && (
              <p className='text-xs'>
                {t('Base price as a share of official price')} ·{' '}
                {formatPercent(
                  preview.base_ratio * 100,
                  toIntlLocale(i18n.resolvedLanguage || i18n.language)
                )}
              </p>
            )}
            <p className='text-muted-foreground text-xs'>
              {source
                ? getUpstreamDisplayName(source, t)
                : t('Entered manually')}
              {effectivePrice.updated_at
                ? ` · ${formatTimestampToDate(effectivePrice.updated_at)}`
                : null}
            </p>
          </>
        )}
      </>
    )
  }

  return (
    <Collapsible
      defaultOpen
      render={<section aria-labelledby={headingId} />}
      className='grid gap-1.5 px-3 py-2.5'
    >
      <div className='flex flex-wrap items-center justify-between gap-1'>
        <h4 id={headingId}>
          <CollapsibleTrigger
            render={<Button type='button' variant='ghost' size='sm' />}
            className='group text-muted-foreground -ms-2 gap-1 text-xs'
          >
            {t('Official price')}
            <ChevronDown
              aria-hidden='true'
              className='size-3 group-aria-expanded:rotate-180'
            />
          </CollapsibleTrigger>
        </h4>
        <Button
          type='button'
          variant='outline'
          size='sm'
          disabled={!query.isSuccess}
          onClick={() => setDialogOpen(true)}
        >
          {price ? t('Edit official price') : t('Set official price')}
        </Button>
      </div>
      <CollapsibleContent className='grid gap-1.5'>
        {content}
      </CollapsibleContent>
      <OfficialPriceDialog
        open={dialogOpen}
        onOpenChange={setDialogOpen}
        modelName={modelName}
        references={references}
      />
    </Collapsible>
  )
}
