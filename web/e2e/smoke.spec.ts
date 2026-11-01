import { expect, test } from '@playwright/test'

test('app loads and reports a healthy backend', async ({ page }) => {
  await page.goto('/')
  await expect(page.getByRole('heading', { name: 'Pinakes' })).toBeVisible()
  await expect(page.getByRole('status')).toHaveText('Sunucu durumu: ok')
})
