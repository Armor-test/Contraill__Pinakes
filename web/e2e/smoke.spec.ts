import { expect, test } from '@playwright/test'

// Runs against a stack started with PINAKES_FAKE_DRIVE=1 (in-memory Drive).
test('backend is healthy', async ({ request }) => {
  const res = await request.get('/api/v1/health')
  expect(await res.json()).toEqual({ status: 'ok', db: 'ok' })
})

test('first registration, upload, download, share with password and limit, language, re-login', async ({ page, browser }) => {
  const nav = (name: string) => page.getByRole('link', { name, exact: true })
  const content = Buffer.from('hello from the pinakes e2e test\n'.repeat(1000))

  await page.goto('/')
  await expect(page.locator('html')).toHaveAttribute('lang', 'en')
  // A fresh server: the first registration (no token) becomes the owner.
  await expect(page.getByRole('heading', { name: 'Create the owner account' })).toBeVisible()
  await page.getByLabel('Username').fill('owner')
  await page.getByLabel('Email').fill('owner@example.com')
  await page.getByLabel('Password').fill('e2e owner password')
  await page.getByRole('button', { name: 'Create the owner account' }).click()

  // Folder + upload through the UI, then a byte-exact download.
  await nav('Files').click()
  await page.getByLabel('New folder name').fill('Documents')
  await page.getByRole('button', { name: 'Create folder' }).click()
  await expect(page.getByRole('button', { name: 'Documents', exact: true })).toBeVisible()
  await page.locator('input[type=file]').setInputFiles({ name: 'notes.txt', mimeType: 'text/plain', buffer: content })
  await expect(page.getByText('Uploaded', { exact: true })).toBeVisible()
  const href = await page.getByRole('link', { name: 'Download notes.txt' }).getAttribute('href')
  expect(Buffer.compare(await (await page.request.get(href!)).body(), content)).toBe(0)
  const partial = await page.request.get(href!, { headers: { Range: 'bytes=6-9' } })
  expect(partial.status()).toBe(206)
  expect(await partial.text()).toBe('from')

  // Sharing is off until the owner enables it.
  await expect(page.getByRole('button', { name: 'Share notes.txt' })).toHaveCount(0)
  await nav('Settings').click()
  await page.getByLabel('Allow users to create share links').check()
  await nav('Files').click()
  await page.getByRole('button', { name: 'Share notes.txt' }).click()
  await page.getByLabel('Password (optional)').fill('open sesame')
  await page.getByLabel('Download limit (0 = unlimited)').fill('1')
  await page.getByRole('button', { name: 'Create link' }).click()
  const link = await page.getByLabel('Link').inputValue()
  expect(link).toMatch(/\/s\/[A-Za-z0-9]{10}$/)

  // An anonymous visitor in a separate browser context.
  const visitor = await browser.newContext()
  const v = await visitor.newPage()
  await v.goto(link)
  await expect(v.getByText('This file is protected with a password.')).toBeVisible()
  await expect(v.getByText('notes.txt')).toHaveCount(0)
  await v.getByLabel('Password').fill('wrong')
  await v.getByRole('button', { name: 'Unlock' }).click()
  await expect(v.getByRole('alert')).toContainText('Wrong username or password')
  await v.getByLabel('Password').fill('open sesame')
  await v.getByRole('button', { name: 'Unlock' }).click()
  await expect(v.getByText('notes.txt')).toBeVisible()
  const dl = await v.getByRole('link', { name: 'Download' }).getAttribute('href')
  expect(Buffer.compare(await (await v.request.get(dl!)).body(), content)).toBe(0)
  expect((await v.request.get(dl!)).status()).toBe(410) // limit of one download reached
  await visitor.close()

  await nav('Shared links').click()
  await expect(page.getByRole('cell', { name: '1 / 1' })).toBeVisible()

  // Language preference persists across reloads.
  await nav('Settings').click()
  await page.getByLabel('Language').selectOption('tr')
  await page.reload()
  await expect(nav('Dosyalar')).toBeVisible()
  await page.getByLabel('Dil').selectOption('en')

  await page.getByRole('button', { name: 'Sign out' }).click()
  await expect(page.getByRole('heading', { name: 'Sign in' })).toBeVisible() // registration is closed now
  await page.getByLabel('Username or email').fill('owner@example.com')
  await page.getByLabel('Password').fill('e2e owner password')
  await page.getByRole('button', { name: 'Sign in' }).click()
  await nav('Files').click()
  await expect(page.getByRole('button', { name: 'Documents', exact: true })).toBeVisible()
})
