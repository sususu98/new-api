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
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useId, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { DateTimePicker } from '@/components/datetime-picker'
import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import { updateSystemOption } from '@/features/system-settings/api'
import { handleServerError } from '@/lib/handle-server-error'
import { requireServerSuccess } from '@/lib/server-error-message'

import { PROMOTION_ENDS_AT_KEY } from '../../lib'

type ModelPromotionDialogProps = {
  open: boolean
  onOpenChange: (open: boolean) => void
  modelName: string
  /** Every saved offer end, keyed by model. */
  promotions: Record<string, number>
}

/** Sets when a model's limited-time offer ends. Prices are not changed. */
export function ModelPromotionDialog(props: ModelPromotionDialogProps) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const labelId = useId()
  // undefined keeps the saved end; null clears it in the picker.
  const [draft, setDraft] = useState<Date | null | undefined>(undefined)
  const [submitted, setSubmitted] = useState(false)

  const saved = props.promotions[props.modelName]
  const savedActive = saved !== undefined && saved * 1000 > Date.now()
  let endsAt: Date | undefined
  if (draft !== undefined) endsAt = draft ?? undefined
  else if (savedActive) endsAt = new Date(saved * 1000)
  const inFuture = endsAt !== undefined && endsAt.getTime() > Date.now()

  const handleOpenChange = (open: boolean) => {
    if (!open) {
      setDraft(undefined)
      setSubmitted(false)
    }
    props.onOpenChange(open)
  }

  const save = useMutation({
    mutationFn: async (end: number | null) => {
      const now = Date.now() / 1000
      // Keep recent deadlines visible for the administrator after expiry.
      const oldest = now - 30 * 24 * 60 * 60
      const next = Object.fromEntries(
        Object.entries(props.promotions).filter(
          ([model, value]) => model !== props.modelName && value > oldest
        )
      )
      if (end !== null) next[props.modelName] = end
      requireServerSuccess(
        await updateSystemOption({
          key: PROMOTION_ENDS_AT_KEY,
          value: JSON.stringify(next),
        })
      )
      return end
    },
    onSuccess: (end) => {
      toast.success(
        end === null
          ? t('Limited-time offer removed')
          : t('Limited-time offer saved')
      )
      handleOpenChange(false)
    },
    onError: (error) => handleServerError(error, t('Failed to update setting')),
    onSettled: () =>
      Promise.all([
        queryClient.invalidateQueries({ queryKey: ['system-options'] }),
        queryClient.invalidateQueries({ queryKey: ['pricing'] }),
      ]),
  })

  const handleSave = () => {
    setSubmitted(true)
    if (!endsAt || !inFuture) return
    save.mutate(Math.floor(endsAt.getTime() / 1000))
  }

  return (
    <Dialog
      open={props.open}
      onOpenChange={handleOpenChange}
      title={t('Limited-time offer for {{model}}', { model: props.modelName })}
      description={t(
        'The model square counts down beside the discount badge until this time. Prices do not change when the offer ends.'
      )}
      contentClassName='sm:max-w-md'
      footer={
        <>
          {saved !== undefined && (
            <Button
              variant='outline'
              className='sm:mr-auto'
              disabled={save.isPending}
              onClick={() => save.mutate(null)}
            >
              {savedActive ? t('End offer') : t('Remove ended offer')}
            </Button>
          )}
          <Button variant='outline' onClick={() => handleOpenChange(false)}>
            {t('Cancel')}
          </Button>
          <Button onClick={handleSave} disabled={save.isPending}>
            {t('Save')}
          </Button>
        </>
      }
    >
      <div
        role='group'
        aria-labelledby={labelId}
        className='flex flex-col gap-2'
      >
        <span id={labelId} className='text-sm font-medium'>
          {t('Offer ends')}
        </span>
        <DateTimePicker
          value={endsAt}
          onChange={(date) => setDraft(date ?? null)}
          placeholder={t('Select date')}
        />
        {submitted && !inFuture && (
          <p role='alert' className='text-destructive text-sm'>
            {t('Choose a time in the future')}
          </p>
        )}
      </div>
    </Dialog>
  )
}
