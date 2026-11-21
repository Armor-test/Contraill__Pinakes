import { expect, test, type Page } from '@playwright/test'

// The second test signs in as the owner the first one registers.
test.describe.configure({ mode: 'serial' })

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
  await page.getByLabel('Password', { exact: true }).fill('e2e owner password')
  await page.getByLabel('Repeat password').fill('e2e owner passwort')
  await page.getByRole('button', { name: 'Create the owner account' }).click()
  await expect(page.getByRole('alert')).toHaveText('The passwords do not match.') // nothing is sent
  await page.getByLabel('Repeat password').fill('e2e owner password')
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
  await page.getByLabel('Username').fill('owner')
  await page.getByLabel('Password').fill('e2e owner password')
  await page.getByRole('button', { name: 'Sign in' }).click()
  await nav('Files').click()
  await expect(page.getByRole('button', { name: 'Documents', exact: true })).toBeVisible()
})

async function signIn(page: Page) {
  await page.goto('/')
  await page.getByLabel('Username').fill('owner')
  await page.getByLabel('Password').fill('e2e owner password')
  await page.getByRole('button', { name: 'Sign in' }).click()
  await expect(page.getByRole('link', { name: 'Storage pool', exact: true })).toBeVisible()
}

// Simulated Google consent (test stack): connect, revoke, wrong account, reconnect.
test('drive connect, revoked grant, wrong-account refusal and reconnect', async ({ page }) => {
  const email = 'pinakes.e2e@gmail.com'
  await signIn(page)
  await page.getByRole('link', { name: 'Storage pool', exact: true }).click()

  await page.getByRole('button', { name: 'Connect Google Drive' }).click()
  await expect(page.getByRole('heading', { name: 'Simulated Google consent' })).toBeVisible()
  await page.getByLabel('Google account').fill(email)
  await page.getByRole('button', { name: 'Allow' }).click()
  await expect(page.getByText('Drive connected.')).toBeVisible()
  const card = page.locator('article.drive', { hasText: email })
  await expect(card.getByText('healthy')).toBeVisible()

  // Route new chunks to the connected account only, then revoke its grant at "Google".
  await page.locator('article.drive', { hasText: 'fake-drive@pinakes.invalid' }).getByRole('button', { name: 'Pause uploads' }).click()
  expect((await page.request.post('/api/v1/dev/fake-google/revoke', { data: { email } })).status()).toBe(204)
  await page.getByRole('link', { name: 'Files', exact: true }).click()
  await page.locator('input[type=file]').setInputFiles({ name: 'probe.txt', mimeType: 'text/plain', buffer: Buffer.from('probe') })
  await expect(page.getByText(/Failed:/)).toBeVisible({ timeout: 30_000 })

  await page.getByRole('link', { name: 'Storage pool', exact: true }).click()
  await expect(card.getByText('sign-in required')).toBeVisible()

  // Reconnect, but sign in with the wrong Google account: refused.
  await card.getByRole('button', { name: 'Reconnect' }).click()
  await expect(page.getByLabel('Google account')).toHaveValue(email) // login_hint
  await page.getByLabel('Google account').fill('someone.else@gmail.com')
  await page.getByRole('button', { name: 'Allow' }).click()
  await expect(page.getByRole('alert').filter({ hasText: 'Reconnect refused' })).toBeVisible()
  await expect(card.getByText('sign-in required')).toBeVisible()

  // The right account: same entry, healthy again.
  await card.getByRole('button', { name: 'Reconnect' }).click()
  await page.getByRole('button', { name: 'Allow' }).click()
  await expect(page.getByText('Drive reconnected.')).toBeVisible()
  await expect(card.getByText('healthy')).toBeVisible()
  await expect(page.locator('article.drive', { hasText: email })).toHaveCount(1)
})

test('saved sign-in vault and owner notifications', async ({ page }) => {
  await signIn(page)
  const nav = (name: string) => page.getByRole('link', { name, exact: true })

  // The vault is opt-in.
  await nav('Storage pool').click()
  const card = page.locator('article.drive', { hasText: 'pinakes.e2e@gmail.com' })
  await expect(card.getByRole('button', { name: 'Saved sign-in' })).toHaveCount(0)
  await nav('Settings').click()
  await page.getByLabel('Let me save Google sign-in details for Drive accounts').check()

  // Every vault action needs the Pinakes password again.
  await nav('Storage pool').click()
  await card.getByRole('button', { name: 'Saved sign-in' }).click()
  await card.getByLabel('Your Pinakes password').fill('not my password')
  await card.getByRole('button', { name: 'Unlock' }).click()
  await expect(card.getByRole('alert')).toBeVisible()
  await card.getByLabel('Your Pinakes password').fill('e2e owner password')
  await card.getByRole('button', { name: 'Unlock' }).click()
  await expect(card.getByLabel('Google email')).toHaveValue('pinakes.e2e@gmail.com') // the typed password must not carry over
  await card.getByLabel('Google password').fill('e2e-google-secret')
  await card.getByRole('button', { name: 'Save sign-in' }).click()
  await expect(card.getByRole('button', { name: 'Copy' })).toBeVisible()
  await expect(card.getByRole('link', { name: 'Open Google sign-in' })).toHaveAttribute('href', /accounts\.google\.com\/.*Email=pinakes\.e2e%40gmail\.com/)

  await page.reload()
  await card.getByRole('button', { name: 'Saved sign-in' }).click()
  await card.getByLabel('Your Pinakes password').fill('e2e owner password')
  await card.getByRole('button', { name: 'Unlock' }).click()
  await expect(card.getByLabel('Google password')).toHaveValue('e2e-google-secret')

  // Consistency check: everything on the fake Drive is accounted for.
  await card.getByRole('button', { name: 'Check files on Drive' }).click()
  await expect(card.getByText(/chunks in use · 0 waiting for deletion · 0 orphaned · 0 other files/)).toBeVisible()

  // With every account paused, the bell reports that nothing can take new files.
  await card.getByRole('button', { name: 'Pause uploads' }).click()
  await expect(card.getByText('disabled')).toBeVisible()
  await page.reload()
  await page.getByRole('button', { name: 'Notifications' }).click()
  await expect(page.getByRole('dialog', { name: 'Notifications' })).toContainText('No Drive account can take new files right now.')
  await page.keyboard.press('Escape')
  await card.getByRole('button', { name: 'Resume uploads' }).click()
  await expect(card.getByText('healthy')).toBeVisible()
})

test('moving data off an account keeps files readable', async ({ page }) => {
  await signIn(page)
  const nav = (name: string) => page.getByRole('link', { name, exact: true })
  const source = page.locator('article.drive', { hasText: 'fake-drive@pinakes.invalid' })
  const target = page.locator('article.drive', { hasText: 'pinakes.e2e@gmail.com' })
  const content = Buffer.from(Array.from({ length: 300_000 }, (_, i) => (i * 7) % 251))

  // Make the new file land on the account that will be drained (an earlier
  // test left that account paused).
  await nav('Storage pool').click()
  await source.getByRole('button', { name: 'Resume uploads' }).click()
  await expect(source.getByText('healthy')).toBeVisible()
  await target.getByRole('button', { name: 'Pause uploads' }).click()
  await expect(target.getByText('disabled')).toBeVisible()
  await nav('Files').click()
  await page.locator('input[type=file]').setInputFiles({ name: 'drain-me.bin', mimeType: 'application/octet-stream', buffer: content })
  await expect(page.getByRole('cell', { name: 'drain-me.bin', exact: true })).toBeVisible({ timeout: 30_000 })
  await nav('Storage pool').click()
  await target.getByRole('button', { name: 'Resume uploads' }).click()
  await expect(target.getByText('healthy')).toBeVisible()

  await source.getByRole('button', { name: 'Move data off' }).click()
  await expect(source.getByText(/move to the other accounts/)).toBeVisible()
  await source.getByRole('button', { name: 'Start moving' }).click()
  const job = page.locator('section.job')
  await expect(job.getByRole('heading', { name: 'Moving data off fake-drive@pinakes.invalid' })).toBeVisible()
  await expect(job.getByText('done', { exact: true })).toBeVisible({ timeout: 60_000 })
  await expect(source.getByText('draining')).toBeVisible()

  const files = await (await page.request.get('/api/v1/files')).json()
  const id = files.find((f: { name: string }) => f.name === 'drain-me.bin').id
  const res = await page.request.get(`/api/v1/files/${id}/content`)
  expect(res.status()).toBe(200)
  expect(Buffer.compare(await res.body(), content)).toBe(0)
})

test('an upload can be paused and resumed', async ({ page }) => {
  await signIn(page)
  await page.getByRole('link', { name: 'Files', exact: true }).click()
  const content = Buffer.from(Array.from({ length: 200_000 }, (_, i) => (i * 13) % 251))

  // Slow chunk uploads down so there is time to pause.
  await page.route('**/api/v1/uploads/*/chunks/*', async (route) => {
    await new Promise((r) => setTimeout(r, 3000))
    await route.continue().catch(() => {}) // the request may have been aborted by the pause
  })
  await page.locator('input[type=file]').setInputFiles({ name: 'pause-me.bin', mimeType: 'application/octet-stream', buffer: content })
  const row = page.locator('.upload-row', { hasText: 'pause-me.bin' })
  await row.getByRole('button', { name: 'Pause' }).click()
  await expect(row.getByRole('button', { name: 'Resume' })).toBeVisible()

  await page.unroute('**/api/v1/uploads/*/chunks/*')
  await row.getByRole('button', { name: 'Resume' }).click()
  await expect(page.getByRole('cell', { name: 'pause-me.bin', exact: true })).toBeVisible({ timeout: 30_000 })

  const files = await (await page.request.get('/api/v1/files')).json()
  const id = files.find((f: { name: string }) => f.name === 'pause-me.bin').id
  const res = await page.request.get(`/api/v1/files/${id}/content`)
  expect(Buffer.compare(await res.body(), content)).toBe(0)
})
