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
import { useCallback, useEffect, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { SectionPageLayout } from '@/components/layout'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Skeleton } from '@/components/ui/skeleton'
import { handleServerError } from '@/lib/handle-server-error'

import {
  getDailyTaskHistory,
  getDailyTaskRules,
  getDailyTaskStatus,
} from './api'
import { DailyTaskCard } from './components/daily-task-card'
import { DailyTaskHistory } from './components/daily-task-history'
import { DailyTaskSummary } from './components/daily-task-summary'
import { formatTaskTokens } from './lib'
import type {
  DailyTaskGrant,
  DailyTaskRulesPayload,
  DailyTaskStatusPayload,
} from './types'

export function DailyTask() {
  const { t } = useTranslation()
  const [status, setStatus] = useState<DailyTaskStatusPayload | null>(null)
  const [rules, setRules] = useState<DailyTaskRulesPayload | null>(null)
  const [grants, setGrants] = useState<DailyTaskGrant[]>([])
  const [loading, setLoading] = useState(true)
  const [disabled, setDisabled] = useState(false)

  const load = useCallback(async () => {
    try {
      setLoading(true)
      const [statusRes, rulesRes, historyRes] = await Promise.all([
        getDailyTaskStatus(),
        getDailyTaskRules(),
        getDailyTaskHistory(),
      ])

      if (statusRes.data) {
        setStatus(statusRes.data)
        setDisabled(!statusRes.data.enabled)
      }
      if (rulesRes.data) {
        setRules(rulesRes.data)
      }
      if (historyRes.data?.items) {
        setGrants(historyRes.data.items)
      }
    } catch (error) {
      handleServerError(error)
    } finally {
      setLoading(false)
    }
  }, [])

  useEffect(() => {
    void load()
  }, [load])

  const taskNames = useMemo(() => {
    const map: Record<string, string> = {}
    for (const task of status?.tasks ?? []) {
      map[task.task_id] = task.name
    }
    return map
  }, [status])

  if (disabled) {
    return (
      <SectionPageLayout>
        <SectionPageLayout.Title>{t('Daily Tasks')}</SectionPageLayout.Title>
        <SectionPageLayout.Content>
          <Alert>
            <AlertTitle>{t('Daily task feature is not enabled')}</AlertTitle>
            <AlertDescription>
              {t('This activity is not running yet. Please check back later.')}
            </AlertDescription>
          </Alert>
        </SectionPageLayout.Content>
      </SectionPageLayout>
    )
  }

  return (
    <SectionPageLayout>
      <SectionPageLayout.Title>{t('Daily Tasks')}</SectionPageLayout.Title>
      <SectionPageLayout.Actions>
        <Button variant='outline' size='sm' onClick={() => void load()}>
          {t('Refresh')}
        </Button>
      </SectionPageLayout.Actions>
      <SectionPageLayout.Content>
        <div className='flex flex-col gap-4'>
          <DailyTaskSummary
            status={status}
            loading={loading}
            memberCoefficient={rules?.member_coefficient ?? 1}
            newUserCoefficient={rules?.new_user_coefficient ?? 1}
          />

          {status?.limits?.monthly_reached && (
            <Alert className='border-warning/40 bg-warning/5'>
              <AlertTitle className='text-warning'>{t('Monthly cap reached')}</AlertTitle>
              <AlertDescription>
                {t(
                  'You have used {{used}} of {{limit}} Token this month. Rewards stay paused until next month.',
                  {
                    used: formatTaskTokens(status.limits.monthly_used),
                    limit: formatTaskTokens(status.limits.monthly_limit),
                  }
                )}
              </AlertDescription>
            </Alert>
          )}

          {status?.invite && (
            <Alert>
              <AlertTitle>{t('Invite Rewards')}</AlertTitle>
              <AlertDescription>
                {t('{{used}} / {{limit}} used this month', {
                  used: status.invite.used,
                  limit: status.invite.limit,
                })}
                {' · '}
                {t(
                  'A friend who signs up with your link and completes their first recharge rewards you 25,000 Token. Rewards are clawed back if that payment is refunded.'
                )}
              </AlertDescription>
            </Alert>
          )}

          <div className='grid gap-3 lg:grid-cols-2'>
            {loading && !status ? (
              Array.from({ length: 4 }).map((_, index) => (
                <Skeleton key={index} className='h-48 w-full rounded-xl' />
              ))
            ) : (
              (status?.tasks ?? []).map((task) => (
                <DailyTaskCard key={task.task_id} task={task} />
              ))
            )}
          </div>

          <DailyTaskHistory
            grants={grants}
            loading={loading}
            taskNames={taskNames}
          />
        </div>
      </SectionPageLayout.Content>
    </SectionPageLayout>
  )
}
