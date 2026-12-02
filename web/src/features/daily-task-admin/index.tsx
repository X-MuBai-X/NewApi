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
import { toast } from 'sonner'

import { SectionPageLayout } from '@/components/layout'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { useIsAdmin } from '@/hooks/use-admin'
import { handleServerError } from '@/lib/handle-server-error'

import {
  cleanupDailyTaskHistory,
  getAdminOverview,
  getAdminTaskCatalog,
  syncAdminTaskCatalog,
} from './api'
import { BudgetOverview } from './components/budget-overview'
import { GrantLedger } from './components/grant-ledger'
import { TaskCatalogEditor } from './components/task-catalog-editor'
import type {
  AdminBudgetStatus,
  AdminGrantTotals,
  AdminOverviewPayload,
  AdminTaskDefinition,
} from './types'

export function DailyTaskAdmin() {
  const { t } = useTranslation()
  const isAdmin = useIsAdmin()
  const [overview, setOverview] = useState<AdminOverviewPayload | null>(null)
  const [tasks, setTasks] = useState<AdminTaskDefinition[]>([])
  const [loading, setLoading] = useState(true)
  const [refreshToken, setRefreshToken] = useState(0)

  const load = useCallback(async () => {
    try {
      setLoading(true)
      const [overviewRes, catalogRes] = await Promise.all([
        getAdminOverview(),
        getAdminTaskCatalog(),
      ])
      if (overviewRes.data) {
        setOverview(overviewRes.data)
      }
      if (catalogRes.data) {
        setTasks(catalogRes.data.tasks ?? [])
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
    for (const task of tasks) {
      map[task.task_id] = task.name
    }
    return map
  }, [tasks])

  if (!isAdmin) {
    return (
      <SectionPageLayout>
        <SectionPageLayout.Title>{t('Daily Task Settings')}</SectionPageLayout.Title>
        <SectionPageLayout.Content>
          <Alert variant='destructive'>
            <AlertTitle>{t('No permission')}</AlertTitle>
            <AlertDescription>
              {t('This page requires administrator privileges.')}
            </AlertDescription>
          </Alert>
        </SectionPageLayout.Content>
      </SectionPageLayout>
    )
  }

  const totals: AdminGrantTotals | null = overview?.totals ?? null
  const budgets: AdminBudgetStatus[] = overview?.budgets ?? []

  return (
    <SectionPageLayout>
      <SectionPageLayout.Title>{t('Daily Task Settings')}</SectionPageLayout.Title>
      <SectionPageLayout.Actions>
        <Button
          size='sm'
          variant='outline'
          onClick={async () => {
            const response = await syncAdminTaskCatalog()
            if (response.success) {
              toast.success(t('Catalog synced'))
              void load()
            } else {
              toast.error(response.message || t('Operation failed'))
            }
          }}
        >
          {t('Sync catalog')}
        </Button>
        <Button
          size='sm'
          variant='outline'
          onClick={async () => {
            const response = await cleanupDailyTaskHistory(90)
            if (response.success) {
              toast.success(t('Cleanup finished'))
              void load()
            } else {
              toast.error(response.message || t('Operation failed'))
            }
          }}
        >
          {t('Cleanup history')}
        </Button>
        <Button size='sm' variant='outline' onClick={() => void load()}>
          {t('Refresh')}
        </Button>
      </SectionPageLayout.Actions>
      <SectionPageLayout.Content>
        <div className='flex flex-col gap-4'>
          <BudgetOverview
            totals={totals}
            budgets={budgets}
            achievement={overview?.achievement ?? []}
            loading={loading}
          />
          <TaskCatalogEditor
            tasks={tasks}
            loading={loading}
            onChanged={() => {
              setRefreshToken((token) => token + 1)
              void load()
            }}
          />
          <GrantLedger taskNames={taskNames} refreshToken={refreshToken} />
        </div>
      </SectionPageLayout.Content>
    </SectionPageLayout>
  )
}
