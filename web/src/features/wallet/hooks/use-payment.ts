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
import i18next from 'i18next'
import { useState, useCallback } from 'react'
import { toast } from 'sonner'

import { handleServerError } from '@/lib/handle-server-error'

import {
  calculateAmount,
  calculateStripeAmount,
  calculateWaffoAmount,
  calculateWaffoPancakeAmount,
  getUserBillingHistory,
  requestPayment,
  requestStripePayment,
  isApiSuccess,
} from '../api'
import {
  isStripePayment,
  isWaffoPayment,
  isWaffoPancakePayment,
  closePaymentWindow,
  openPaymentWindow,
  submitPaymentForm,
} from '../lib'
import { watchPaymentOrder } from '../lib/payment-status'
import type { AmountRequest, AmountResponse } from '../types'

// ============================================================================
// Payment Hook
// ============================================================================

type AmountCalculator = (request: AmountRequest) => Promise<AmountResponse>

export interface PaymentAmountCalculators {
  regular: AmountCalculator
  stripe: AmountCalculator
  waffo: AmountCalculator
  waffoPancake: AmountCalculator
}

const defaultPaymentAmountCalculators: PaymentAmountCalculators = {
  regular: calculateAmount,
  stripe: calculateStripeAmount,
  waffo: calculateWaffoAmount,
  waffoPancake: calculateWaffoPancakeAmount,
}

export async function requestPaymentAmount(
  topupAmount: number,
  paymentType: string,
  calculators: PaymentAmountCalculators = defaultPaymentAmountCalculators
): Promise<number> {
  let calculator = calculators.regular
  if (isStripePayment(paymentType)) {
    calculator = calculators.stripe
  } else if (isWaffoPayment(paymentType)) {
    calculator = calculators.waffo
  } else if (isWaffoPancakePayment(paymentType)) {
    calculator = calculators.waffoPancake
  }

  const response = await calculator({ amount: topupAmount })
  if (!isApiSuccess(response) || !response.data) {
    return 0
  }

  return Number.parseFloat(response.data)
}

export interface UsePaymentOptions {
  /** Called once the order reached the successful state, e.g. to refresh the balance. */
  onPaymentSuccess?: () => void | Promise<void>
}

export function usePayment(options: UsePaymentOptions = {}) {
  const onPaymentSuccess = options.onPaymentSuccess
  const [amount, setAmount] = useState<number>(0)
  const [calculating, setCalculating] = useState(false)
  const [processing, setProcessing] = useState(false)

  // Calculate payment amount
  const calculatePaymentAmount = useCallback(
    async (topupAmount: number, paymentType: string) => {
      try {
        setCalculating(true)
        const calculatedAmount = await requestPaymentAmount(
          topupAmount,
          paymentType
        )
        setAmount(calculatedAmount)
        return calculatedAmount
      } catch {
        setAmount(0)
        return 0
      } finally {
        setCalculating(false)
      }
    },
    []
  )

  // Watch the order after the payment page was opened: the gateway only
  // answers with a plain "success" text, so the order list is the only place
  // that tells us whether the payment was really credited.
  const watchPaymentCompletion = useCallback(
    (params: Record<string, unknown>, paymentWindow: Window | null) => {
      const tradeNo =
        typeof params.out_trade_no === 'string' ? params.out_trade_no : ''
      if (!tradeNo) {
        closePaymentWindow(paymentWindow)
        return
      }
      const handle = watchPaymentOrder({
        tradeNo,
        fetchOrders: async () => {
          const response = await getUserBillingHistory(1, 20)
          if (!response.success) {
            return []
          }
          return response.data?.items ?? []
        },
      })
      void handle.done.then(async (status) => {
        if (status === 'success') {
          // The order is credited, so the payment page is not needed anymore.
          closePaymentWindow(paymentWindow)
          toast.success(i18next.t('Payment successful'))
          await onPaymentSuccess?.()
          return
        }
        // A failed or unfinished payment keeps its page: the user may still
        // retry in the payment window.
        if (status === 'unknown') {
          toast.error(i18next.t('Payment timed out'))
          return
        }
        toast.error(i18next.t('Payment failed'))
      })
    },
    [onPaymentSuccess]
  )

  // Process payment
  const processPayment = useCallback(
    async (topupAmount: number, paymentType: string) => {
      const isStripe = isStripePayment(paymentType)
      const amount = Math.floor(topupAmount)

      // The payment window must be opened during the click gesture, so it has
      // to happen before the first await. When the popup is blocked we fall
      // back to the plain new tab behaviour.
      const paymentWindow = isStripe ? null : openPaymentWindow()

      try {
        setProcessing(true)

        const response = isStripe
          ? await requestStripePayment({
              amount,
              payment_method: 'stripe',
            })
          : await requestPayment({
              amount,
              payment_method: paymentType,
            })

        if (!isApiSuccess(response)) {
          closePaymentWindow(paymentWindow)
          handleServerError(response, i18next.t('Payment request failed'))
          return false
        }

        // Handle Stripe payment
        if (isStripe && response.data?.pay_link) {
          window.open(response.data.pay_link as string, '_blank')
          toast.success(i18next.t('Redirecting to payment page...'))
          return true
        }

        // Handle non-Stripe payment
        if (!isStripe && response.data) {
          const url = (response as unknown as { url?: string }).url
          if (url) {
            submitPaymentForm(url, response.data, paymentWindow)
            toast.success(i18next.t('Redirecting to payment page...'))
            watchPaymentCompletion(response.data, paymentWindow)
            return true
          }
        }

        closePaymentWindow(paymentWindow)
        return false
      } catch (error) {
        closePaymentWindow(paymentWindow)
        handleServerError(error, i18next.t('Payment request failed'))
        return false
      } finally {
        setProcessing(false)
      }
    },
    [watchPaymentCompletion]
  )

  return {
    amount,
    calculating,
    processing,
    calculatePaymentAmount,
    processPayment,
    setAmount,
  }
}
