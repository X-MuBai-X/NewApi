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
import { afterEach, describe, expect, test, vi } from 'vitest'

import type { TopupRecord } from '../../types'
import { readPaymentOrderStatus, watchPaymentOrder } from '../payment-status'

const TRADE_NO = 'USR1NOorder0001'

function createOrder(overrides: Partial<TopupRecord> = {}): TopupRecord {
  return {
    id: 1,
    user_id: 1,
    amount: 1,
    money: 1,
    trade_no: TRADE_NO,
    payment_method: 'alipay',
    create_time: 1,
    status: 'pending',
    ...overrides,
  }
}

describe('readPaymentOrderStatus', () => {
  test('reports pending when the order is not visible yet', () => {
    expect(readPaymentOrderStatus(undefined)).toBe('unknown')
  })

  test('reports success when the order is credited', () => {
    expect(readPaymentOrderStatus(createOrder({ status: 'success' }))).toBe(
      'success'
    )
  })

  test('reports expired when the order expired', () => {
    expect(readPaymentOrderStatus(createOrder({ status: 'expired' }))).toBe(
      'expired'
    )
  })

  test('reports pending while the order waits for the gateway callback', () => {
    expect(readPaymentOrderStatus(createOrder())).toBe('pending')
  })
})

describe('watchPaymentOrder', () => {
  afterEach(() => {
    vi.useRealTimers()
  })

  test('resolves with success once the gateway credited the order', async () => {
    vi.useFakeTimers()
    const fetchOrders = vi
      .fn<() => Promise<TopupRecord[]>>()
      .mockResolvedValueOnce([])
      .mockResolvedValue([createOrder({ status: 'success' })])

    const handle = watchPaymentOrder({
      tradeNo: TRADE_NO,
      fetchOrders,
      intervalMs: 1000,
    })

    await vi.advanceTimersByTimeAsync(1000)

    await expect(handle.done).resolves.toBe('success')
  })

  test('resolves with expired when the order expired instead of being paid', async () => {
    vi.useFakeTimers()
    const fetchOrders = vi
      .fn<() => Promise<TopupRecord[]>>()
      .mockResolvedValue([createOrder({ status: 'expired' })])

    const handle = watchPaymentOrder({
      tradeNo: TRADE_NO,
      fetchOrders,
      intervalMs: 1000,
    })

    await vi.advanceTimersByTimeAsync(0)

    await expect(handle.done).resolves.toBe('expired')
  })

  test('resolves with unknown when the order is never confirmed', async () => {
    vi.useFakeTimers()
    const fetchOrders = vi
      .fn<() => Promise<TopupRecord[]>>()
      .mockResolvedValue([])

    const handle = watchPaymentOrder({
      tradeNo: TRADE_NO,
      fetchOrders,
      intervalMs: 1000,
      timeoutMs: 2000,
    })

    await vi.advanceTimersByTimeAsync(2000)

    await expect(handle.done).resolves.toBe('unknown')
  })

  test('stops polling after the watch was cancelled', async () => {
    vi.useFakeTimers()
    const fetchOrders = vi
      .fn<() => Promise<TopupRecord[]>>()
      .mockResolvedValue([])

    const handle = watchPaymentOrder({
      tradeNo: TRADE_NO,
      fetchOrders,
      intervalMs: 1000,
    })

    await vi.advanceTimersByTimeAsync(0)
    handle.cancel()
    await vi.advanceTimersByTimeAsync(5000)

    await expect(handle.done).resolves.toBe('unknown')
    expect(fetchOrders).toHaveBeenCalledTimes(1)
  })
})
