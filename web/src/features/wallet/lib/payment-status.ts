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
import type { TopupRecord } from '../types'

// ============================================================================
// Payment Order Status
// ============================================================================

/**
 * 易支付网关在支付完成后只会返回一个纯文本的 `success`，不会告诉商户前端
 * 订单是否已经入账。入账与否由服务端回调决定，所以前端必须轮询自己的充值
 * 订单列表，等订单落到终态再给用户反馈。
 */
export type PaymentOrderStatus =
  | 'success'
  | 'pending'
  | 'expired'
  | 'failed'
  | 'unknown'

export interface WatchPaymentOrderOptions {
  /** Merchant order number of the payment that was started. */
  tradeNo: string
  /** Loads the recharge orders of the current user. */
  fetchOrders: () => Promise<TopupRecord[]>
  /** Delay between two polls, in milliseconds. */
  intervalMs?: number
  /** How long to keep polling before giving up, in milliseconds. */
  timeoutMs?: number
}

export interface WatchPaymentOrderHandle {
  /** Resolves once the order reached a final state or the watch timed out. */
  done: Promise<PaymentOrderStatus>
  /** Stop polling. */
  cancel: () => void
}

const DEFAULT_INTERVAL_MS = 2000
const DEFAULT_TIMEOUT_MS = 5 * 60 * 1000

/**
 * Read the state of one order. `unknown` means the order is not visible yet,
 * which is normal right after the order was created.
 */
export function readPaymentOrderStatus(
  order: TopupRecord | undefined
): PaymentOrderStatus {
  if (!order) {
    return 'unknown'
  }
  const status = String(order.status)
  if (status === 'success') {
    return 'success'
  }
  if (status === 'expired') {
    return 'expired'
  }
  if (status === 'failed') {
    return 'failed'
  }
  return 'pending'
}

/**
 * Poll the recharge orders until the given order reaches a final state.
 *
 * The watcher never rejects: a failed poll is retried on the next tick, and a
 * timeout resolves with `unknown` so the caller can tell the user that the
 * payment was not confirmed.
 */
export function watchPaymentOrder(
  options: WatchPaymentOrderOptions
): WatchPaymentOrderHandle {
  const intervalMs = options.intervalMs ?? DEFAULT_INTERVAL_MS
  const timeoutMs = options.timeoutMs ?? DEFAULT_TIMEOUT_MS
  const deadline = Date.now() + timeoutMs

  let timer: ReturnType<typeof setTimeout> | null = null
  let stopped = false
  let resolveDone: (status: PaymentOrderStatus) => void = () => {}

  const done = new Promise<PaymentOrderStatus>((resolve) => {
    resolveDone = resolve
  })

  const stop = () => {
    stopped = true
    if (timer) {
      clearTimeout(timer)
      timer = null
    }
  }

  const finish = (status: PaymentOrderStatus) => {
    if (stopped) {
      return
    }
    stop()
    resolveDone(status)
  }

  const poll = async () => {
    if (stopped) {
      return
    }
    try {
      const orders = await options.fetchOrders()
      const order = orders.find((item) => item.trade_no === options.tradeNo)
      const status = readPaymentOrderStatus(order)
      if (status === 'success' || status === 'expired' || status === 'failed') {
        finish(status)
        return
      }
    } catch {
      // A failed poll must not end the watch, the next tick retries.
    }
    if (stopped) {
      return
    }
    if (Date.now() >= deadline) {
      finish('unknown')
      return
    }
    timer = setTimeout(() => {
      void poll()
    }, intervalMs)
  }

  void poll()

  return {
    done,
    cancel: () => {
      if (stopped) {
        return
      }
      stop()
      resolveDone('unknown')
    },
  }
}
