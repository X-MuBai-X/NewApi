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
import { CalendarClock, Crown, Gift, TrendingUp } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { IconBadge, type IconBadgeTone } from '@/components/ui/icon-badge'
import { Skeleton } from '@/components/ui/skeleton'

import { formatTaskTokens } from '../lib'
import type { DailyTaskStatusPayload } from '../types'

interface DailyTaskSummaryProps {
  status: DailyTaskStatusPayload | null
  loading?: boolean
  memberCoefficient: number
  newUserCoefficient: number
}

export function DailyTaskSummary(props: DailyTaskSummaryProps) {
  const { t } = useTranslation()

  if (props.loading) {
    return (
      <div className='grid grid-cols-2 divide-x rounded-lg border md:grid-cols-4'>
        {['earned', 'daily', 'monthly', 'bonus'].map((key) => (
          <div key={key} className='min-w-0 px-2.5 py-2.5 sm:px-5 sm:py-4'>
            <Skeleton className='h-3.5 w-full' />
            <Skeleton className='mt-2 h-6 w-full sm:h-7' />
            <Skeleton className='mt-1.5 hidden h-3.5 w-24 md:block' />
          </div>
        ))}
      </div>
    )
  }

  const limits = props.status?.limits
  const isMember = limits?.monthly_scope === 'member'

  const stats: {
    label: string
    value: string
    description: string
    icon: typeof Gift
    tone: IconBadgeTone
  }[] = [
    {
      label: t('Earned Today'),
      value: formatTaskTokens(props.status?.total_earned ?? 0),
      description: t('Tokens credited to your wallet'),
      icon: Gift,
      tone: 'success',
    },
    {
      label: t('Daily Cap'),
      value: `${formatTaskTokens(limits?.daily_used ?? 0)} / ${formatTaskTokens(limits?.daily_limit ?? 0)}`,
      description: t('Per-day reward limit'),
      icon: CalendarClock,
      tone: 'info',
    },
    {
      label: t('Monthly Cap'),
      value: `${formatTaskTokens(limits?.monthly_used ?? 0)} / ${formatTaskTokens(limits?.monthly_limit ?? 0)}`,
      description: isMember ? t('Member monthly limit') : t('Free user monthly limit'),
      icon: TrendingUp,
      tone: limits?.monthly_reached ? 'warning' : 'chart-4',
    },
    {
      label: t('Bonus Multiplier'),
      value: `×${props.memberCoefficient}`,
      description: t('New user bonus ×{{factor}}', { factor: props.newUserCoefficient }),
      icon: Crown,
      tone: 'chart-2',
    },
  ]

  return (
    <div className='grid grid-cols-2 divide-x rounded-lg border md:grid-cols-4'>
      {stats.map((item) => (
        <div key={item.label} className='min-w-0 px-2.5 py-2.5 sm:px-5 sm:py-4'>
          <div className='flex items-center gap-1.5 sm:gap-2.5'>
            <IconBadge tone={item.tone} size='stat'>
              <item.icon />
            </IconBadge>
            <div className='text-muted-foreground truncate text-[11px] font-medium tracking-wider uppercase sm:text-xs'>
              {item.label}
            </div>
          </div>

          <div className='text-foreground mt-1.5 font-mono text-sm font-bold tracking-tight break-all tabular-nums sm:mt-2.5 sm:text-2xl'>
            {item.value}
          </div>
          <div className='text-muted-foreground/60 mt-1 hidden text-xs md:block'>
            {item.description}
          </div>
        </div>
      ))}
    </div>
  )
}
