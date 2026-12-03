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
import { Timer } from 'lucide-react'
import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Badge } from '@/components/ui/badge'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { toIntlLocale } from '@/i18n/languages'
import { formatTimestampToDate } from '@/lib/format'
import { cn } from '@/lib/utils'

import { formatPromotionTimeLeft, getPromotionTimeLeft } from '../lib/promotion'

/** Counts down a limited-time offer and disappears when it ends. */
export function ModelPromotionCountdown(props: { endsAt: number }) {
  const { t, i18n } = useTranslation()
  const [now, setNow] = useState(() => Date.now())

  useEffect(() => {
    if (props.endsAt * 1000 <= now) return
    // Wake just past each whole minute left, where the shown time changes;
    // the last one is the deadline.
    const left = Math.max(props.endsAt * 1000 - Date.now(), 0)
    const timer = window.setTimeout(
      () => setNow(Date.now()),
      (left % 60_000) + 1
    )
    return () => window.clearTimeout(timer)
  }, [props.endsAt, now])

  const timeLeft = getPromotionTimeLeft(props.endsAt, now)
  if (!timeLeft) return null
  const time = formatPromotionTimeLeft(
    timeLeft,
    toIntlLocale(i18n.resolvedLanguage || i18n.language)
  )
  // The last day stands out.
  const lastDay = timeLeft.unit !== 'day'

  return (
    <Tooltip>
      <TooltipTrigger
        render={
          <Badge
            tabIndex={0}
            className={cn(
              'cursor-default tabular-nums',
              lastDay
                ? 'bg-rose-600 text-white'
                : 'border-rose-600/40 bg-rose-600/10 text-rose-700 dark:text-rose-300'
            )}
          />
        }
      >
        <Timer aria-hidden='true' />
        {t('Limited time · {{time}} left', { time })}
      </TooltipTrigger>
      <TooltipContent>
        {t('Offer ends {{time}}', {
          time: formatTimestampToDate(props.endsAt),
        })}
      </TooltipContent>
    </Tooltip>
  )
}
