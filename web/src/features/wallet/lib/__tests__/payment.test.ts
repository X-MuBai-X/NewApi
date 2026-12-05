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
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest'

import {
  PAYMENT_WINDOW_NAME,
  closePaymentWindow,
  openPaymentWindow,
  submitPaymentForm,
} from '../payment'

const PAY_URL = 'http://pay.example.com/submit.php'
const PAY_PARAMS = {
  pid: '10001',
  out_trade_no: 'USR28NOorder0001',
  money: '1.00',
  sign: 'abc123',
}

let submittedForms: HTMLFormElement[]

beforeEach(() => {
  submittedForms = []
  vi.spyOn(HTMLFormElement.prototype, 'submit').mockImplementation(
    function submit(this: HTMLFormElement) {
      submittedForms.push(this)
    }
  )
})

afterEach(() => {
  vi.restoreAllMocks()
  document.body.innerHTML = ''
})

function createPaymentWindow(): {
  window: Window
  document: Document
  close: ReturnType<typeof vi.fn>
} {
  const popupDocument = document.implementation.createHTMLDocument('payment')
  const close = vi.fn()
  const paymentWindow = {
    document: popupDocument,
    close,
    name: PAYMENT_WINDOW_NAME,
  } as unknown as Window
  return { window: paymentWindow, document: popupDocument, close }
}

describe('openPaymentWindow', () => {
  test('opens a named window so the payment page can be closed later', () => {
    const open = vi
      .spyOn(window, 'open')
      .mockReturnValue(createPaymentWindow().window)

    const paymentWindow = openPaymentWindow()

    expect(open).toHaveBeenCalledWith('', PAYMENT_WINDOW_NAME)
    expect(paymentWindow).not.toBeNull()
  })
})

describe('submitPaymentForm', () => {
  test('submits inside the payment window instead of opening another tab', () => {
    const { window: paymentWindow, document: popupDocument } =
      createPaymentWindow()

    submitPaymentForm(PAY_URL, PAY_PARAMS, paymentWindow)

    expect(submittedForms).toHaveLength(1)
    expect(submittedForms[0].ownerDocument).toBe(popupDocument)
    expect(submittedForms[0].getAttribute('action')).toBe(PAY_URL)
    expect(submittedForms[0].getAttribute('method')).toBe('POST')
    // The payment page must stay in the window we can close, so no target.
    expect(submittedForms[0].getAttribute('target')).toBeNull()
    // The form must not end up in the page the user is looking at.
    expect(document.body.querySelector('form')).toBeNull()
  })

  test('sends every payment parameter as a hidden field', () => {
    const { window: paymentWindow, document: popupDocument } =
      createPaymentWindow()

    submitPaymentForm(PAY_URL, PAY_PARAMS, paymentWindow)

    const fields = [...popupDocument.querySelectorAll('input')]
    const values = fields.map((field) => [field.name, field.value])
    expect(values).toEqual(
      Object.entries(PAY_PARAMS).map(([key, value]) => [key, String(value)])
    )
    expect(fields.every((field) => field.type === 'hidden')).toBe(true)
  })

  test('falls back to a new tab when no payment window is available', () => {
    submitPaymentForm(PAY_URL, PAY_PARAMS, null)

    expect(submittedForms).toHaveLength(1)
    expect(submittedForms[0].ownerDocument).toBe(document)
    expect(submittedForms[0].getAttribute('target')).toBe('_blank')
  })
})

describe('closePaymentWindow', () => {
  test('closes the payment window', () => {
    const { window: paymentWindow, close } = createPaymentWindow()

    closePaymentWindow(paymentWindow)

    expect(close).toHaveBeenCalledTimes(1)
  })

  test('does nothing when there is no payment window', () => {
    expect(() => closePaymentWindow(null)).not.toThrow()
  })
})
