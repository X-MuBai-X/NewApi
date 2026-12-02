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
import { api } from '@/lib/api'

import type {
  AdminDailyTaskSettings,
  AdminGrantPayload,
  AdminOverviewPayload,
  AdminTaskCatalogPayload,
  AdminTaskUpdatePayload,
} from './types'

// ============================================================================
// Daily Task Admin API
// ============================================================================

export async function getAdminTaskCatalog(): Promise<{
  success: boolean
  message?: string
  data?: AdminTaskCatalogPayload
}> {
  const res = await api.get('/api/daily_task/admin/catalog')
  return res.data
}

export async function updateAdminTask(
  taskId: string,
  payload: AdminTaskUpdatePayload
): Promise<{ success: boolean; message?: string }> {
  const res = await api.put(`/api/daily_task/admin/tasks/${taskId}`, payload)
  return res.data
}

export async function syncAdminTaskCatalog(): Promise<{
  success: boolean
  message?: string
}> {
  const res = await api.post('/api/daily_task/admin/catalog/sync')
  return res.data
}

export async function getAdminGrants(params: {
  user_id?: string
  task_id?: string
  business_date?: string
  revoked?: string
  page?: number
  page_size?: number
}): Promise<{ success: boolean; message?: string; data?: AdminGrantPayload }> {
  const query = new URLSearchParams()
  if (params.user_id) query.set('user_id', params.user_id)
  if (params.task_id) query.set('task_id', params.task_id)
  if (params.business_date) query.set('business_date', params.business_date)
  if (params.revoked) query.set('revoked', params.revoked)
  query.set('page', String(params.page ?? 1))
  query.set('page_size', String(params.page_size ?? 50))

  const res = await api.get(`/api/daily_task/admin/grants?${query.toString()}`)
  return res.data
}

export async function getAdminOverview(): Promise<{
  success: boolean
  message?: string
  data?: AdminOverviewPayload
}> {
  const res = await api.get('/api/daily_task/admin/overview')
  return res.data
}

export async function getAdminSettings(): Promise<{
  success: boolean
  message?: string
  data?: AdminDailyTaskSettings
}> {
  const res = await api.get('/api/daily_task/admin/settings')
  return res.data
}

export async function revokeAdminInviteReward(payload: {
  inviter_id: number
  invited_user_id: number
}): Promise<{ success: boolean; message?: string }> {
  const res = await api.post('/api/daily_task/admin/invite/revoke', payload)
  return res.data
}

export async function cleanupDailyTaskHistory(retentionDays: number): Promise<{
  success: boolean
  message?: string
}> {
  const res = await api.post(
    `/api/daily_task/admin/cleanup?retention_days=${retentionDays}`
  )
  return res.data
}
