import { expect, test } from '@playwright/test'

const apiBase = process.env.E2E_API_BASE_URL
const otp = process.env.E2E_OTP
test.skip(!apiBase || !otp, 'Set E2E_API_BASE_URL and E2E_OTP for a running local API with SIMULATED_OTP_CODE.')

test('logs in against a running local API', async ({ page }) => {
  await page.goto('/login')
  await page.getByLabel('Mobile number').fill('+265990000001')
  await page.getByRole('button', { name: 'Send one-time code' }).click()
  await expect(page.getByRole('heading', { name: 'Enter your code' })).toBeVisible()
  await page.getByLabel('6-digit code').fill(otp!)
  await page.getByRole('button', { name: 'Verify and continue' }).click()
  await expect(page).toHaveURL(/home/)
  await expect(page.getByRole('heading', { name: 'Home' })).toBeVisible()
})
