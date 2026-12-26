/**
 * User daily check-in API endpoints.
 */

import { apiClient } from './client'

export interface UserCheckinRecord {
  id: number
  user_id: number
  checkin_date: string
  reward_amount: number
  balance_after: number
  source: string
  created_at: string
}

export interface CheckinRecord {
  checkin_date: string
  quota_awarded: number
  reward_amount: number
}

export interface CheckinStats {
  total_quota: number
  total_checkins: number
  checkin_count: number
  checked_in_today: boolean
  records: CheckinRecord[]
}

export interface CheckinStatus {
  enabled: boolean
  reward_amount: number
  reward_mode?: 'fixed' | 'random'
  reward_min_amount?: number
  reward_max_amount?: number
  checked_in: boolean
  checked_in_today: boolean
  checkin_date: string
  next_available_at: string
  next_checkin_at: string
  last_checkin_at?: string | null
  streak_days: number
  balance?: number
  message?: string
  awarded_amount?: number
  new_balance?: number
  record?: UserCheckinRecord
  stats?: CheckinStats
}

export interface CheckinResult extends CheckinStatus {
  message?: string
  awarded_amount?: number
  new_balance?: number
}

function currentUsernameTimezone(): string | undefined {
  try {
    return Intl.DateTimeFormat().resolvedOptions().timeZone || undefined
  } catch {
    return undefined
  }
}

export async function getCheckinStatus(month?: string): Promise<CheckinStatus> {
  const { data } = await apiClient.get<CheckinStatus>('/user/checkin/status', {
    params: month ? { month } : undefined,
  })
  return data
}

export async function submitCheckin(): Promise<CheckinResult> {
  const { data } = await apiClient.post<CheckinResult>('/user/checkin', undefined, {
    params: { timezone: currentUsernameTimezone() },
  })
  return data
}

export const checkinAPI = {
  getStatus: getCheckinStatus,
  checkin: submitCheckin,
}

export default checkinAPI
