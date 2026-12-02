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

import { formatTaskTokens } from '@/features/daily-task/lib'

import type {
  AdminAchievement,
  AdminBudgetStatus,
  AdminGrantTotals,
} from '../types'

interface BudgetOverviewProps {
  totals: AdminGrantTotals | null
  budgets: AdminBudgetStatus[]
  achievement: AdminAchievement[]
  loading?: boolean
}

const LEVEL_STYLE: Record<AdminBudgetStatus['level'], string> = {
  normal: 'text-success',
  warn: 'text-warning',
  high: 'text-warning',
  circuit_breaker: 'text-destructive',
}

function scopeLabel(t: (key: string) => string, scope: string): string {
  switch (scope) {
    case 'global_daily':
      return t('Global daily budget')
    case 'global_monthly':
      return t('Global monthly budget')
    case 't13_monthly':
      return t('Invite reward budget')
    default:
      return scope
  }
}

export function BudgetOverview(props: BudgetOverviewProps) {
  const { t } = useTranslation()

  return (
    <div className='flex flex-col gap-3'>
      <Card size='sm' className='gap-3'>
        <CardHeader className='gap-1'>
          <CardTitle className='text-base'>{t('Reward Cost')}</CardTitle>
          <CardDescription>
            {t('Credits actually handed out, counted from the grant ledger.')}
          </CardDescription>
        </CardHeader>
        <CardContent>
          <div className='grid grid-cols-2 gap-3 md:grid-cols-4'>
            {[
              {
                label: t('Today'),
                value: formatTaskTokens(props.totals?.day_amount ?? 0),
                hint: `${props.totals?.day_count ?? 0} ${t('grants')}`,
              },
              {
                label: t('This Month'),
                value: formatTaskTokens(props.totals?.month_amount ?? 0),
                hint: `${props.totals?.month_count ?? 0} ${t('grants')}`,
              },
              {
                label: t('Revoked'),
                value: formatTaskTokens(props.totals?.revoked_amount ?? 0),
                hint: `${props.totals?.revoked_count ?? 0} ${t('grants')}`,
              },
              {
                label: t('Business Date'),
                value: props.totals?.business_date ?? '-',
                hint: props.totals?.business_month ?? '-',
              },
            ].map((item) => (
              <div key={item.label} className='rounded-lg border px-3 py-2'>
                <div className='text-muted-foreground text-[11px] font-medium tracking-wider uppercase'>
                  {item.label}
                </div>
                <div className='mt-1 font-mono text-lg font-bold tabular-nums break-all'>
                  {item.value}
                </div>
                <div className='text-muted-foreground/60 mt-0.5 text-xs'>
                  {item.hint}
                </div>
              </div>
            ))}
          </div>
        </CardContent>
      </Card>

      <Card size='sm' className='gap-3'>
        <CardHeader className='gap-1'>
          <CardTitle className='text-base'>{t('Budget Lines')}</CardTitle>
          <CardDescription>
            {t('Every grant reserves budget atomically before it is paid out.')}
          </CardDescription>
        </CardHeader>
        <CardContent className='flex flex-col gap-3'>
          {props.budgets.length === 0 ? (
            <div className='text-muted-foreground text-sm'>
              {props.loading ? t('Loading...') : t('No data')}
            </div>
          ) : (
            props.budgets.map((budget) => (
              <div key={budget.scope} className='flex flex-col gap-1'>
                <div className='flex items-center justify-between gap-2 text-sm'>
                  <span className='font-medium'>
                    {scopeLabel(t, budget.scope)}
                    <span className='text-muted-foreground ml-1 font-mono text-xs'>
                      {budget.period}
                    </span>
                  </span>
                  <span className='flex items-center gap-2'>
                    <span className='text-muted-foreground font-mono text-xs tabular-nums'>
                      {formatTaskTokens(budget.used_amount)} /{' '}
                      {formatTaskTokens(budget.limit)}
                    </span>
                    <Badge
                      variant='outline'
                      className={cn(LEVEL_STYLE[budget.level])}
                    >
                      {budget.level === 'circuit_breaker'
                        ? t('Circuit breaker')
                        : budget.level === 'high'
                          ? t('High')
                          : budget.level === 'warn'
                            ? t('Warning')
                            : t('Normal')}
                    </Badge>
                  </span>
                </div>
                <Progress value={Math.min(100, Math.round(budget.ratio * 100))} />
              </div>
            ))
          )}
        </CardContent>
      </Card>

      <Card size='sm' className='gap-3'>
        <CardHeader className='gap-1'>
          <CardTitle className='text-base'>{t('Task Achievement')}</CardTitle>
          <CardDescription>
            {t('Unique users who claimed each task today.')}
          </CardDescription>
        </CardHeader>
        <CardContent>
          <div className='flex flex-col divide-y'>
            {props.achievement.length === 0 ? (
              <div className='text-muted-foreground py-4 text-center text-sm'>
                {props.loading ? t('Loading...') : t('No data')}
              </div>
            ) : (
              props.achievement.map((item) => (
                <div key={item.task_id} className='flex items-center gap-3 py-2 text-sm'>
                  <span className='min-w-0 flex-1 truncate font-medium'>
                    {item.name || item.task_id}
                  </span>
                  <span className='text-muted-foreground font-mono text-xs tabular-nums'>
                    {item.granted_users} {t('users')}
                  </span>
                  <span className='font-mono font-semibold tabular-nums'>
                    {formatTaskTokens(item.granted_amount)}
                  </span>
                </div>
              ))
            )}
          </div>
        </CardContent>
      </Card>
    </div>
  )
}
