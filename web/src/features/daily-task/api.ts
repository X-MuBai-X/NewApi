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
  DailyTaskApiResponse,
  DailyTaskHistoryPayload,
  DailyTaskRulesPayload,
  DailyTaskStatusPayload,
} from './types'

// ============================================================================
// Daily Task API
// ============================================================================

/**
 * Get the current user's daily task status.
 *
 * The endpoint performs a synchronous evaluation first, so the returned
 * progress always matches the latest server-side events.
 */
export async function getDailyTaskStatus(): Promise<DailyTaskApiResponse<DailyTaskStatusPayload>> {
  const res = await api.get('/api/daily_task/status')
  return res.data as DailyTaskApiResponse<DailyTaskStatusPayload>
}

/**
 * Get the current user's reward history.
 */
export async function getDailyTaskHistory(
  limit = 50
): Promise<DailyTaskApiResponse<DailyTaskHistoryPayload>> {
  const res = await api.get(`/api/daily_task/history?limit=${limit}`)
  return res.data as DailyTaskApiResponse<DailyTaskHistoryPayload>
}

/**
 * Get the public rule description (thresholds, amounts, caps).
 */
export async function getDailyTaskRules(): Promise<DailyTaskApiResponse<DailyTaskRulesPayload>> {
  const res = await api.get('/api/daily_task/rules')
  return res.data as DailyTaskApiResponse<DailyTaskRulesPayload>
}
