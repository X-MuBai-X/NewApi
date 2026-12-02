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
import type { TFunction } from 'i18next'

// ============================================================================
// Daily Task Helpers
//
// 1 Token = 1 quota unit on the backend, so the raw numbers coming from the
// API are already Token counts and can be displayed as-is.
// ============================================================================

/**
 * Format a Token amount with thousands separators.
 */
export function formatTaskTokens(tokens: number): string {
  return Math.round(tokens || 0).toLocaleString()
}

/**
 * Describe what a tier requires, in the user's language.
 */
export function describeTierRequirement(
  t: TFunction,
  metric: string,
  threshold: number,
  threshold2: number
): string {
  switch (metric) {
    case 'checkin':
      return t('Check in once today')
    case 'call_count':
      return t('{{count}} successful calls today', { count: threshold })
    case 'stream_count':
      return t('{{count}} streaming calls today', { count: threshold })
    case 'model_diversity':
      return t('Call {{count}} different models, at least {{times}} times each', {
        count: threshold,
        times: threshold2,
      })
    case 'hour_bucket':
      return t('Active across {{count}} different hour blocks', { count: threshold })
    case 'prompt_tokens':
      return t('A single request with {{count}}+ prompt tokens', { count: threshold })
    case 'full_attendance':
      return t('Complete every daily task')
    case 'profile_complete':
      return t('Email, nickname and password all set')
    case 'invite_charge':
      return t('Invited friend completes first recharge')
    default:
      return t('{{count}}', { count: threshold })
  }
}

/**
 * Progress of the current tier as a 0–100 percentage.
 *
 * The progress value and target come from the server; when the target is
 * missing the bar stays empty instead of guessing.
 */
export function tierProgressRatio(
  progressValue: number,
  progressTarget: number
): number {
  if (!progressTarget || progressTarget <= 0) {
    return 0
  }
  const ratio = (progressValue / progressTarget) * 100
  return Math.max(0, Math.min(100, Math.round(ratio)))
}

/**
 * Cycle type label.
 */
export function describeCycleType(t: TFunction, cycleType: string): string {
  switch (cycleType) {
    case 'once':
      return t('One time')
    case 'monthly':
      return t('Monthly')
    default:
      return t('Daily')
  }
}

// ============================================================================
// Built-in task labels
//
// The catalog is stored in the database, where the seeded name and description
// are the Chinese defaults. The user-facing page shows the localized label
// instead — unless an administrator renamed the task in the admin page, in
// which case the database content wins so that custom wording is respected.
// ============================================================================

const DEFAULT_TASK_NAMES: Record<string, string> = {
  T1: '每日签到',
  T2: '今日对话',
  T3: '流式体验',
  T4: '换模型试试',
  T5: '跨时段活跃',
  T6: '当日全勤',
  T12: '完善账号资料',
  T13: '邀请好友完成首充',
}

/**
 * Localized display name of a task.
 */
export function taskDisplayName(
  t: TFunction,
  taskId: string,
  dbName: string
): string {
  if (dbName !== DEFAULT_TASK_NAMES[taskId]) {
    return dbName
  }
  switch (taskId) {
    case 'T1':
      return t('Daily check-in')
    case 'T2':
      return t("Today's conversations")
    case 'T3':
      return t('Streaming experience')
    case 'T4':
      return t('Try another model')
    case 'T5':
      return t('Cross-hour activity')
    case 'T6':
      return t('Full daily attendance')
    case 'T12':
      return t('Complete account profile')
    case 'T13':
      return t('Invite a friend to recharge')
    default:
      return dbName
  }
}

/**
 * Localized display description of a task.
 */
export function taskDisplayDescription(
  t: TFunction,
  taskId: string,
  dbName: string,
  dbDescription: string
): string {
  if (dbName !== DEFAULT_TASK_NAMES[taskId]) {
    return dbDescription
  }
  switch (taskId) {
    case 'T1':
      return t('Check in once today to claim')
    case 'T2':
      return t('Ladder of successful calls today')
    case 'T3':
      return t('Reach the streaming call threshold today')
    case 'T4':
      return t('Call at least two different models today')
    case 'T5':
      return t('Stay active across several hour blocks')
    case 'T6':
      return t('Finish every daily task, long prompts included')
    case 'T12':
      return t('Set email, nickname and password')
    case 'T13':
      return t('Your friend signs up and completes their first recharge')
    default:
      return dbDescription
  }
}
