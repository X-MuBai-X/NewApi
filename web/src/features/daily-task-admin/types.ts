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
// Daily Task Admin Types
// ============================================================================

export interface AdminTaskTier {
  tier_index: number
  metric: string
  threshold: number
  threshold2: number
  amount: number
  amount_cycle: number[]
  use_multiplier: boolean
}

export interface AdminTaskDefinition {
  task_id: string
  name: string
  description: string
  cycle_type: string
  max_count: number
  include_in_full: boolean
  enabled: boolean
  sort: number
  version: number
  tiers: AdminTaskTier[]
}

export interface AdminTaskCatalogPayload {
  tasks: AdminTaskDefinition[]
}

export interface AdminGrant {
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

export interface AdminGrantPayload {
  items: AdminGrant[]
  total: number
  page: number
}

export interface AdminBudgetStatus {
  scope: string
  period: string
  used_amount: number
  limit: number
  ratio: number
  level: 'normal' | 'warn' | 'high' | 'circuit_breaker'
}

export interface AdminGrantTotals {
  business_date: string
  business_month: string
  day_amount: number
  month_amount: number
  day_count: number
  month_count: number
  revoked_amount: number
  revoked_count: number
}

export interface AdminAchievement {
  task_id: string
  name: string
  granted_users: number
  granted_amount: number
}

export interface AdminDailyTaskSettings {
  enabled: boolean
  gray_enabled: boolean
  gray_percent: number
  member_coefficient: number
  new_user_coefficient: number
  new_user_window_hours: number
  daily_user_limit: number
  monthly_user_limit_free: number
  monthly_user_limit_member: number
  global_daily_limit: number
  global_monthly_limit: number
  t13_monthly_count: number
  t13_monthly_budget: number
  t13_daily_count: number
  t13_invited_user_window_days: number
  warn_ratio: number
  high_ratio: number
  whitelist_users?: number[]
  reference_call_cost?: number
  reference_prompt_token_cost?: number
  reference_completion_tokens?: number
  reference_completion_token_cost?: number
}

export interface AdminOverviewPayload {
  totals: AdminGrantTotals
  budgets: AdminBudgetStatus[]
  achievement: AdminAchievement[]
  settings: AdminDailyTaskSettings
}

export interface AdminTaskUpdatePayload {
  name: string
  description: string
  cycle_type: string
  max_count: number
  include_in_full: boolean
  enabled: boolean
  sort: number
  tiers: {
    metric: string
    threshold: number
    threshold2: number
    amount: number
    amount_cycle: number[]
    use_multiplier: boolean
  }[]
}
