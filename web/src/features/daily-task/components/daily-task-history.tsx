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

import { formatTaskTokens, taskDisplayName } from '../lib'
import type { DailyTaskGrant } from '../types'

interface DailyTaskHistoryProps {
  grants: DailyTaskGrant[]
  loading?: boolean
  taskNames: Record<string, string>
}

export function DailyTaskHistory(props: DailyTaskHistoryProps) {
  const { t } = useTranslation()

  return (
    <Card size='sm' className='gap-3'>
      <CardHeader className='gap-1'>
        <CardTitle className='text-base'>{t('Reward History')}</CardTitle>
        <CardDescription>
          {t('Every reward that was credited to your wallet.')}
        </CardDescription>
      </CardHeader>
      <CardContent>
        {props.grants.length === 0 ? (
          <div className='text-muted-foreground py-6 text-center text-sm'>
            {props.loading ? t('Loading...') : t('No reward records yet')}
          </div>
        ) : (
          <div className='flex flex-col divide-y'>
            {props.grants.map((grant) => (
              <div
                key={grant.id}
                className='flex items-center gap-3 py-2 text-sm'
              >
                <div className='min-w-0 flex-1'>
                  <div className='truncate font-medium'>
                    {taskDisplayName(
                      t,
                      grant.task_id,
                      props.taskNames[grant.task_id] ?? grant.task_id
                    )}
                  </div>
                  <div className='text-muted-foreground text-xs'>
                    {grant.grant_date} · {t('Tier {{index}}', { index: grant.tier_index + 1 })}
                    {grant.member_coefficient !== 1 && (
                      <> · ×{grant.member_coefficient}</>
                    )}
                    {grant.new_user_coefficient !== 1 && (
                      <> · ×{grant.new_user_coefficient}</>
                    )}
                  </div>
                </div>
                <div className='flex shrink-0 items-center gap-2'>
                  {grant.revoked && (
                    <Badge variant='destructive'>{t('Revoked')}</Badge>
                  )}
                  <span
                    className={`font-mono font-semibold tabular-nums ${grant.revoked ? 'text-muted-foreground line-through' : ''}`}
                  >
                    {formatTaskTokens(grant.amount)}
                  </span>
                </div>
              </div>
            ))}
          </div>
        )}
      </CardContent>
    </Card>
  )
}
