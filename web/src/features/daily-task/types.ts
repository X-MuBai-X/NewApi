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

// ============================================================================
// Daily Task Types
// ============================================================================

export type DailyTaskCycleType = 'daily' | 'once' | 'monthly'

export interface DailyTaskTierStatus {
  tier_index: number
  metric: string
  threshold: number
  threshold2: number
  amount: number
  use_multiplier: boolean
  achieved: boolean
  granted: boolean
  granted_amount: number
}

export interface DailyTaskStatus {
  task_id: string
  name: string
  description: string
  cycle_type: DailyTaskCycleType
  achieved_tier: number
  granted_tier: number
  progress_value: number
  progress_target: number
  tiers: DailyTaskTierStatus[]
}

export interface DailyTaskLimitInfo {
  daily_limit: number
  daily_used: number
  monthly_limit: number
  monthly_used: number
  monthly_scope: string
  monthly_reached: boolean
  business_date: string
  business_month: string
}

export interface DailyTaskInviteInfo {
  used: number
  limit: number
}

export interface DailyTaskStatusPayload {
  enabled: boolean
  business_date: string
  total_earned: number
  tasks: DailyTaskStatus[]
  limits: DailyTaskLimitInfo
  invite: DailyTaskInviteInfo
}

export interface DailyTaskGrant {
  id: number
  user_id: number
  task_id: string
  business_date: string
  tier_index: number
  seq: number
  base_amount: number
  member_coefficient: number
  new_user_coefficient: number
  amount: number
  ref_user_id: number
  grant_date: string
  revocable_until: number
  revoked: boolean
  revoke_reason: string
  created_at: number
}

export interface DailyTaskHistoryPayload {
  items: DailyTaskGrant[]
  total: number
}

export interface DailyTaskRuleTier {
  tier_index: number
  metric: string
  threshold: number
  threshold2: number
  amount: number
  use_multiplier: boolean
}

export interface DailyTaskRule {
  task_id: string
  name: string
  description: string
  cycle_type: DailyTaskCycleType
  max_count: number
  include_in_full: boolean
  tiers: DailyTaskRuleTier[]
}

export interface DailyTaskRulesPayload {
  enabled: boolean
  member_coefficient: number
  new_user_coefficient: number
  new_user_window_hours: number
  daily_limit: number
  monthly_limit_free: number
  monthly_limit_member: number
  tasks: DailyTaskRule[]
}

export interface DailyTaskApiResponse<T> {
  success: boolean
  message?: string
  data?: T
}
