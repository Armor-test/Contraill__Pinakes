import { expect, test } from '@playwright/test'

test('backend is healthy', async ({ request }) => {
  const res = await request.get('/api/v1/health')
  expect(await res.json()).toEqual({ status: 'ok', db: 'ok' })
})

test('owner setup, folders, language switch, logout and login', async ({ page }) => {
  const token = process.env.PINAKES_SETUP_TOKEN
  if (!token) throw new Error('PINAKES_SETUP_TOKEN must match the server under test')

  await page.goto('/')
  await expect(page.locator('html')).toHaveAttribute('lang', 'en')
  await expect(page.getByRole('heading', { name: 'Initial setup' })).toBeVisible()
  await page.getByLabel('Setup token').fill(token)
  await page.getByLabel('Username').fill('owner')
  await page.getByLabel('Password').fill('e2e owner password')
  await page.getByRole('button', { name: 'Initial setup' }).click()

  await expect(page.getByRole('button', { name: 'Users', exact: true })).toBeVisible()
  await page.getByLabel('New folder name').fill('Documents')
  await page.getByRole('button', { name: 'Create folder' }).click()
  await expect(page.getByRole('button', { name: '📁 Documents' })).toBeVisible()

  await page.getByRole('button', { name: 'Settings', exact: true }).click()
  await page.getByLabel('Language').selectOption('tr')
  await expect(page.getByRole('button', { name: 'Dosyalar', exact: true })).toBeVisible()
  await page.reload()
  await expect(page.getByRole('button', { name: 'Dosyalar', exact: true })).toBeVisible() // persisted
  await page.getByRole('button', { name: 'Ayarlar' }).click()
  await page.getByLabel('Dil').selectOption('en')

  await page.getByRole('button', { name: 'Sign out' }).click()
  await page.getByLabel('Username').fill('owner')
  await page.getByLabel('Password').fill('e2e owner password')
  await page.getByRole('button', { name: 'Sign in' }).click()
  await page.getByRole('button', { name: 'Files', exact: true }).click()
  await expect(page.getByRole('button', { name: '📁 Documents' })).toBeVisible()
})
