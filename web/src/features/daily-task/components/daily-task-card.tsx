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
import { Check, Lock } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Badge } from '@/components/ui/badge'
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from '@/components/ui/card'
import { Progress } from '@/components/ui/progress'
import { cn } from '@/lib/utils'

import {
  describeCycleType,
  describeTierRequirement,
  formatTaskTokens,
  taskDisplayDescription,
  taskDisplayName,
  tierProgressRatio,
} from '../lib'
import type { DailyTaskStatus } from '../types'

interface DailyTaskCardProps {
  task: DailyTaskStatus
}

export function DailyTaskCard(props: DailyTaskCardProps) {
  const { t } = useTranslation()
  const { task } = props

  const allGranted = task.tiers.length > 0 && task.granted_tier >= task.tiers.length - 1
  const anyGranted = task.granted_tier >= 0
  const nextTier = task.tiers[task.achieved_tier + 1] ?? null
  const ratio = tierProgressRatio(task.progress_value, task.progress_target)

  return (
    <Card size='sm' className='gap-3'>
      <CardHeader className='gap-1'>
        <div className='flex items-start justify-between gap-3'>
          <div className='min-w-0'>
            <CardTitle className='truncate text-base'>
              {taskDisplayName(t, task.task_id, task.name)}
            </CardTitle>
            <CardDescription className='mt-0.5'>
              {taskDisplayDescription(
                t,
                task.task_id,
                task.name,
                task.description
              )}
            </CardDescription>
          </div>
          <div className='flex shrink-0 flex-col items-end gap-1'>
            <Badge variant='outline'>{describeCycleType(t, task.cycle_type)}</Badge>
            {allGranted ? (
              <Badge className='bg-success/10 text-success'>
                <Check className='mr-1 size-3' />
                {t('All tiers claimed')}
              </Badge>
            ) : anyGranted ? (
              <Badge className='bg-info/10 text-info'>{t('Partially claimed')}</Badge>
            ) : (
              <Badge variant='secondary'>{t('Not started')}</Badge>
            )}
          </div>
        </div>
      </CardHeader>

      <CardContent className='flex flex-col gap-2'>
        {task.tiers.map((tier) => {
          const granted = tier.granted
          const achieved = tier.achieved
          return (
            <div
              key={tier.tier_index}
              className={cn(
                'flex items-center gap-3 rounded-lg border px-3 py-2 text-sm',
                granted && 'border-success/40 bg-success/5',
                !granted && achieved && 'border-info/40 bg-info/5',
                !achieved && 'border-border'
              )}
            >
              <div className='shrink-0'>
                {granted ? (
                  <Check className='text-success size-4' />
                ) : achieved ? (
                  <Check className='text-info size-4' />
                ) : (
                  <Lock className='text-muted-foreground/50 size-4' />
                )}
              </div>

              <div className='min-w-0 flex-1'>
                <div className='truncate'>
                  {describeTierRequirement(
                    t,
                    tier.metric,
                    tier.threshold,
                    tier.threshold2
                  )}
                </div>
                {granted && tier.granted_amount > 0 && (
                  <div className='text-muted-foreground mt-0.5 text-xs'>
                    {t('Credited {{amount}} Token', {
                      amount: formatTaskTokens(tier.granted_amount),
                    })}
                  </div>
                )}
              </div>

              <div className='shrink-0 text-right'>
                <div className='font-mono font-semibold tabular-nums'>
                  {formatTaskTokens(tier.amount)}
                </div>
                <div className='text-muted-foreground text-[11px]'>
                  {tier.use_multiplier ? t('Token × bonus') : t('Token')}
                </div>
              </div>
            </div>
          )
        })}

        {nextTier && (
          <div className='mt-1 flex flex-col gap-1.5'>
            <div className='text-muted-foreground flex items-center justify-between text-xs'>
              <span>
                {t('Next: {{requirement}}', {
                  requirement: describeTierRequirement(
                    t,
                    nextTier.metric,
                    nextTier.threshold,
                    nextTier.threshold2
                  ),
                })}
              </span>
              <span className='font-mono tabular-nums'>
                {formatTaskTokens(task.progress_value)} /{' '}
                {formatTaskTokens(task.progress_target)}
              </span>
            </div>
            <Progress value={ratio} />
          </div>
        )}
      </CardContent>
    </Card>
  )
}
