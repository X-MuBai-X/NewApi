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
import { useCallback, useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { handleServerError } from '@/lib/handle-server-error'

import { formatTaskTokens } from '@/features/daily-task/lib'

import { getAdminGrants } from '../api'
import type { AdminGrant } from '../types'

interface GrantLedgerProps {
  taskNames: Record<string, string>
  refreshToken: number
}

export function GrantLedger(props: GrantLedgerProps) {
  const { t } = useTranslation()
  const [grants, setGrants] = useState<AdminGrant[]>([])
  const [total, setTotal] = useState(0)
  const [page, setPage] = useState(1)
  const [loading, setLoading] = useState(true)
  const [userId, setUserId] = useState('')
  const [taskId, setTaskId] = useState('')
  const [revoked, setRevoked] = useState('')

  const load = useCallback(async () => {
    try {
      setLoading(true)
      const response = await getAdminGrants({
        user_id: userId || undefined,
        task_id: taskId || undefined,
        revoked: revoked || undefined,
        page,
        page_size: 50,
      })
      if (response.data) {
        setGrants(response.data.items ?? [])
        setTotal(response.data.total ?? 0)
      }
    } catch (error) {
      handleServerError(error)
    } finally {
      setLoading(false)
    }
  }, [page, taskId, userId, revoked])

  useEffect(() => {
    void load()
  }, [load, props.refreshToken])

  return (
    <Card size='sm' className='gap-3'>
      <CardHeader className='gap-1'>
        <CardTitle className='text-base'>{t('Grant Ledger')}</CardTitle>
        <CardDescription>
          {t('Append-only record of every reward, with the coefficient snapshot taken at grant time.')}
        </CardDescription>
      </CardHeader>
      <CardContent className='flex flex-col gap-3'>
        <div className='flex flex-wrap items-end gap-2'>
          <label className='flex flex-col gap-1 text-xs'>
            <span className='text-muted-foreground'>{t('User ID')}</span>
            <Input
              className='w-32'
              value={userId}
              onChange={(event) => {
                setUserId(event.target.value)
                setPage(1)
              }}
            />
          </label>
          <label className='flex flex-col gap-1 text-xs'>
            <span className='text-muted-foreground'>{t('Task ID')}</span>
            <Input
              className='w-32'
              value={taskId}
              onChange={(event) => {
                setTaskId(event.target.value)
                setPage(1)
              }}
            />
          </label>
          <label className='flex flex-col gap-1 text-xs'>
            <span className='text-muted-foreground'>{t('Status')}</span>
            <select
              className='border-input bg-transparent h-9 rounded-md border px-3 text-sm'
              value={revoked}
              onChange={(event) => {
                setRevoked(event.target.value)
                setPage(1)
              }}
            >
              <option value=''>{t('All')}</option>
              <option value='false'>{t('Active')}</option>
              <option value='true'>{t('Revoked')}</option>
            </select>
          </label>
          <Button size='sm' variant='outline' onClick={() => void load()}>
            {t('Search')}
          </Button>
          <span className='text-muted-foreground ml-auto text-xs'>
            {t('{{count}} records', { count: total })}
          </span>
        </div>

        {loading && grants.length === 0 ? (
          <div className='text-muted-foreground py-4 text-center text-sm'>
            {t('Loading...')}
          </div>
        ) : grants.length === 0 ? (
          <div className='text-muted-foreground py-4 text-center text-sm'>
            {t('No records')}
          </div>
        ) : (
          <div className='overflow-x-auto'>
            <table className='w-full text-sm'>
              <thead className='text-muted-foreground border-b text-left text-xs'>
                <tr>
                  <th className='py-2 pr-3 font-medium'>#</th>
                  <th className='py-2 pr-3 font-medium'>{t('User')}</th>
                  <th className='py-2 pr-3 font-medium'>{t('Task')}</th>
                  <th className='py-2 pr-3 font-medium'>{t('Tier')}</th>
                  <th className='py-2 pr-3 font-medium'>{t('Base')}</th>
                  <th className='py-2 pr-3 font-medium'>{t('Coefficients')}</th>
                  <th className='py-2 pr-3 text-right font-medium'>{t('Amount')}</th>
                  <th className='py-2 font-medium'>{t('Date')}</th>
                </tr>
              </thead>
              <tbody className='divide-y'>
                {grants.map((grant) => (
                  <tr key={grant.id}>
                    <td className='text-muted-foreground py-2 pr-3 font-mono text-xs'>
                      {grant.id}
                    </td>
                    <td className='py-2 pr-3 font-mono text-xs'>{grant.user_id}</td>
                    <td className='py-2 pr-3'>
                      {props.taskNames[grant.task_id] ?? grant.task_id}
                      {grant.ref_user_id > 0 && (
                        <span className='text-muted-foreground ml-1 font-mono text-xs'>
                          → {grant.ref_user_id}
                        </span>
                      )}
                    </td>
                    <td className='py-2 pr-3 font-mono text-xs'>
                      {grant.tier_index + 1}
                    </td>
                    <td className='text-muted-foreground py-2 pr-3 font-mono text-xs tabular-nums'>
                      {formatTaskTokens(grant.base_amount)}
                    </td>
                    <td className='text-muted-foreground py-2 pr-3 font-mono text-xs'>
                      ×{grant.member_coefficient} / ×{grant.new_user_coefficient}
                    </td>
                    <td className='py-2 pr-3 text-right font-mono font-semibold tabular-nums'>
                      <span className='flex items-center justify-end gap-2'>
                        {grant.revoked && (
                          <Badge variant='destructive'>{t('Revoked')}</Badge>
                        )}
                        {formatTaskTokens(grant.amount)}
                      </span>
                    </td>
                    <td className='text-muted-foreground py-2 font-mono text-xs'>
                      {grant.grant_date}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}

        <div className='flex items-center justify-end gap-2'>
          <Button
            size='sm'
            variant='outline'
            disabled={page <= 1}
            onClick={() => setPage((current) => Math.max(1, current - 1))}
          >
            {t('Previous')}
          </Button>
          <span className='text-muted-foreground text-xs'>{page}</span>
          <Button
            size='sm'
            variant='outline'
            disabled={grants.length < 50}
            onClick={() => setPage((current) => current + 1)}
          >
            {t('Next')}
          </Button>
        </div>
      </CardContent>
    </Card>
  )
}
