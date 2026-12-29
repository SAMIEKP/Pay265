import { fireEvent, render, screen } from '@testing-library/react'
import { MemoryRouter, Route, Routes } from 'react-router-dom'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { LoginPage } from './LoginPage'
import { ConfirmPage } from './ConfirmPage'
import { ScanPage } from './ScanPage'

vi.mock('../api/client', async () => {
  const actual = await vi.importActual<typeof import('../api/client')>('../api/client')
  return { ...actual, apiRequest: vi.fn() }
})
vi.mock('../auth/session', () => ({ setSessionToken: vi.fn() }))

import { apiRequest } from '../api/client'
import { setSessionToken } from '../auth/session'
const mockRequest = vi.mocked(apiRequest)

describe('customer flow screens', () => {
  beforeEach(() => { vi.clearAllMocks(); Object.defineProperty(navigator, 'onLine', { configurable: true, value: true }) })

  it('requests OTP, verifies it, stores the session token and navigates home', async () => {
    mockRequest.mockResolvedValueOnce({ otp_sent: true }).mockResolvedValueOnce({ session_token: 'session-test' })
    render(<MemoryRouter initialEntries={['/login']}><Routes><Route path="/login" element={<LoginPage />} /><Route path="/home" element={<h1>Home screen</h1>} /></Routes></MemoryRouter>)
    fireEvent.change(screen.getByLabelText('Mobile number'), { target: { value: '0991234567' } })
    fireEvent.click(screen.getByRole('button', { name: 'Send one-time code' }))
    expect(await screen.findByRole('heading', { name: 'Enter your code' })).toBeInTheDocument()
    expect(mockRequest).toHaveBeenNthCalledWith(1, '/auth/otp/request', expect.objectContaining({ body: JSON.stringify({ phone: '+265991234567' }) }))
    fireEvent.change(screen.getByLabelText('6-digit code'), { target: { value: '123456' } })
    fireEvent.click(screen.getByRole('button', { name: 'Verify and continue' }))
    expect(await screen.findByRole('heading', { name: 'Home screen' })).toBeInTheDocument()
    expect(setSessionToken).toHaveBeenCalledWith('session-test')
  })

  it('shows pending and does not submit a second payment after a pending response', async () => {
    mockRequest.mockResolvedValue({ payment_id: 'pay-1', transfer_id: '', status: 'pending', amount_tambala: 1250 })
    render(<MemoryRouter initialEntries={[{ pathname: '/confirm', state: { validatedQR: { type: 'merchant', merchant_code: 'M265-1', recipient_name: 'Mwayi Market', amount_tambala: 1250 } } }]}><Routes><Route path="/confirm" element={<ConfirmPage />} /><Route path="/receipt" element={<h1>Payment pending</h1>} /></Routes></MemoryRouter>)
    fireEvent.change(screen.getByLabelText('Enter your PIN'), { target: { value: '1234' } })
    fireEvent.click(screen.getByRole('button', { name: 'Pay now' }))
    expect(await screen.findByRole('heading', { name: 'Payment pending' })).toBeInTheDocument()
    expect(mockRequest).toHaveBeenCalledTimes(1)
  })

  it('sends pasted QR text to API validation and navigates with canonical response', async () => {
    mockRequest.mockResolvedValue({ type: 'merchant', merchant_code: 'M265-1', recipient_name: 'Verified Shop', amount_tambala: 500 })
    render(<MemoryRouter initialEntries={['/scan']}><Routes><Route path="/scan" element={<ScanPage />} /><Route path="/confirm" element={<h1>Confirm verified shop</h1>} /></Routes></MemoryRouter>)
    fireEvent.change(screen.getByLabelText('Paste QR text'), { target: { value: 'untrusted raw QR payload' } })
    fireEvent.click(screen.getByRole('button', { name: 'Validate QR code' }))
    expect(await screen.findByRole('heading', { name: 'Confirm verified shop' })).toBeInTheDocument()
    expect(mockRequest).toHaveBeenCalledWith('/qr/parse', expect.objectContaining({ body: JSON.stringify({ qr_text: 'untrusted raw QR payload' }) }))
  })
})
