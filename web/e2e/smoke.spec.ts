import { expect, test } from '@playwright/test'

test('backend is healthy', async ({ request }) => {
  const res = await request.get('/api/v1/health')
  expect(await res.json()).toEqual({ status: 'ok', db: 'ok' })
})

test('owner setup, folder creation, logout and login', async ({ page }) => {
  const token = process.env.PINAKES_SETUP_TOKEN
  if (!token) throw new Error('PINAKES_SETUP_TOKEN must match the server under test')

  await page.goto('/')
  await expect(page.getByRole('heading', { name: 'İlk kurulum' })).toBeVisible()
  await page.getByLabel('Kurulum anahtarı').fill(token)
  await page.getByLabel('Kullanıcı adı').fill('owner')
  await page.getByLabel('Parola').fill('e2e owner password')
  await page.getByRole('button', { name: 'İlk kurulum' }).click()

  await expect(page.getByRole('button', { name: 'Kullanıcılar' })).toBeVisible()
  await page.getByLabel('Yeni klasör adı').fill('Belgeler')
  await page.getByRole('button', { name: 'Klasör oluştur' }).click()
  await expect(page.getByRole('button', { name: '📁 Belgeler' })).toBeVisible()

  await page.getByRole('button', { name: 'Çıkış' }).click()
  await page.getByLabel('Kullanıcı adı').fill('owner')
  await page.getByLabel('Parola').fill('e2e owner password')
  await page.getByRole('button', { name: 'Giriş' }).click()
  await expect(page.getByRole('button', { name: '📁 Belgeler' })).toBeVisible()
})
