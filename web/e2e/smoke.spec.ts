import { expect, test } from '@playwright/test'

test('backend is healthy', async ({ request }) => {
  const res = await request.get('/api/v1/health')
  expect(await res.json()).toEqual({ status: 'ok', db: 'ok' })
})

test('owner setup, folders, upload without drive, language switch, logout and login', async ({ page }) => {
  const token = process.env.PINAKES_SETUP_TOKEN
  if (!token) throw new Error('PINAKES_SETUP_TOKEN must match the server under test')
  const nav = (name: string) => page.getByRole('link', { name, exact: true })

  await page.goto('/')
  await expect(page.locator('html')).toHaveAttribute('lang', 'en')
  await expect(page.getByRole('heading', { name: 'Initial setup' })).toBeVisible()
  await page.getByLabel('Setup token').fill(token)
  await page.getByLabel('Username').fill('owner')
  await page.getByLabel('Password').fill('e2e owner password')
  await page.getByRole('button', { name: 'Initial setup' }).click()

  await expect(nav('Users')).toBeVisible()
  await nav('Files').click()
  await page.getByLabel('New folder name').fill('Documents')
  await page.getByRole('button', { name: 'Create folder' }).click()
  await expect(page.getByRole('button', { name: 'Documents', exact: true })).toBeVisible()

  // No Drive is connected on this stack: the upload must fail with a clear message.
  await page.locator('input[type=file]').setInputFiles({ name: 'hello.txt', mimeType: 'text/plain', buffer: Buffer.from('hello') })
  await expect(page.getByText('No Drive account is connected')).toBeVisible()

  await nav('Settings').click()
  await page.getByLabel('Language').selectOption('tr')
  await expect(nav('Dosyalar')).toBeVisible()
  await page.reload()
  await expect(nav('Dosyalar')).toBeVisible() // persisted
  await page.getByLabel('Dil').selectOption('en')

  await page.getByRole('button', { name: 'Sign out' }).click()
  await page.getByLabel('Username').fill('owner')
  await page.getByLabel('Password').fill('e2e owner password')
  await page.getByRole('button', { name: 'Sign in' }).click()
  await nav('Files').click()
  await expect(page.getByRole('button', { name: 'Documents', exact: true })).toBeVisible()
})
