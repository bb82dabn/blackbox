import { test, expect, type Page } from '@playwright/test'
import fs from 'fs'
import path from 'path'

const SHOTS = path.resolve(process.cwd(), '../docs/screenshots')
fs.mkdirSync(SHOTS, { recursive: true })

async function checkToolbar(page: Page) {
  const header = page.locator('header').filter({ has: page.locator('button[aria-label="Search servers, incidents, logs"]') })
  await expect(header).toBeVisible()
  await expect(header.locator('button[aria-label^="Search"]:visible')).toHaveCount(1)
  const overflow = await header.evaluate(el => {
    const bounds = el.getBoundingClientRect()
    return Array.from(el.querySelectorAll('button[aria-label^="Search"], button[aria-label^="Search"] span, select'))
      .filter(node => {
        const r = node.getBoundingClientRect()
        return r.width && (r.y < bounds.y || r.bottom > bounds.bottom || r.left < bounds.left || r.right > bounds.right)
      }).map(node => node.tagName)
  })
  expect(overflow).toEqual([])
}

async function shot(page: Page, name: string, testInfo: any) {
  if (testInfo.project.name !== 'desktop') return
  await checkToolbar(page)
  if (name === 'overview') {
    for (const selector of ['header button[aria-haspopup="listbox"] span.font-medium', 'header button[aria-haspopup="menu"] span', 'a[title="Investigate Disk I/O"] .mono', 'a[title="Investigate Network throughput"] .mono']) {
      const label = page.locator(selector).first()
      await expect(label).toBeVisible()
      expect(await label.evaluate(el => el.scrollWidth <= el.clientWidth)).toBe(true)
    }
  }
  await page.screenshot({
    path: path.join(SHOTS, `${name}.png`),
    animations: 'disabled',
    mask: name === 'settings-fleet' ? [page.locator('span.mono.break-all').filter({ hasText: 'bbinv_' })] : [],
    maskColor: '#334155',
  })
}

async function login(page: Page) {
  await page.goto('/login')
  await expect(page.getByRole('heading', { name: 'Sign in' })).toBeVisible()
  await page.getByLabel('Username').fill('demo')
  await page.getByLabel('Password').fill('demo-blackbox-123')
  await page.getByRole('button', { name: 'Sign in' }).click()
  await expect(page).not.toHaveURL(/\/login/)
  await expect(page.getByRole('heading', { name: /Overview|Fleet/ }).first()).toBeVisible({ timeout: 15_000 })
}

async function go(page: Page, linkName: string, heading: string | RegExp) {
  await page.getByRole('link', { name: linkName, exact: true }).first().click()
  await expect(page.getByRole('heading', { name: heading }).first()).toBeVisible({ timeout: 15_000 })
}

async function setRange(page: Page, range: string) {
  const sel = page.getByLabel('Time range').first()
  await sel.selectOption(range)
}

// The demo dataset is a fixed historical window ending at seed time. Enter
// historical mode inside the recorded window so pages that require recent
// snapshots (filesystems, containers, network) show recorded data.
async function enterHistoricalDemo(page: Page, agoMs = 60_000) {
  // Anchor inside the recorded demo window using the latest recorded sample,
  // since the demo dataset is fixed at seed time.
  const res = await page.request.get('/api/v1/hosts/demo-server')
  const info = await res.json()
  const latest = info?.latest_sample?.ts || info?.host?.last_observation || Date.now()
  const ts = Math.max(0, latest - agoMs)
  await page.goto(`/?host=demo-server&mode=historical&range=6h&time=${ts}`)
  await expect(page.getByRole('heading', { name: 'Overview' })).toBeVisible({ timeout: 15_000 })
  await expect(page.getByText(/Historical view/).first()).toBeVisible()
}

test.describe.serial('BlackBox demo walkthrough', () => {
  test('login and live overview shows real recorded synthetic demo data', async ({ page }, testInfo) => {
    await page.goto('/login')
    await expect(page.getByText('Demo environment (synthetic data only).')).toBeVisible()
    await page.getByLabel('Username').fill('demo')
    await page.getByLabel('Password').fill('demo-blackbox-123')
    await page.getByRole('button', { name: 'Sign in' }).click()
    await expect(page.getByRole('heading', { name: 'Overview' })).toBeVisible({ timeout: 15_000 })
    await expect(page.getByText('This is an isolated synthetic demo environment')).toBeVisible()
    await expect(page.getByText('CPU utilization')).toBeVisible()
    await expect(page.getByText('Overall system health')).toBeVisible()
    await expect(page.getByText('Activity feed')).toBeVisible()
    await expect(page.getByText('Recorder storage')).toBeVisible()
    // Metric card values come from API (non-dash numbers).
    const cpuCard = page.locator('a', { hasText: 'CPU utilization' }).first()
    await expect(cpuCard).toContainText('%')
    await expect(page.getByText('Storage mounts')).toBeVisible()
    // Capture a recorded moment. The fixed demo stops generating samples after seeding.
    await enterHistoricalDemo(page)
    await expect(cpuCard).toContainText('%')
    await expect(page.getByText('Storage mounts')).toBeVisible()
    await shot(page, 'overview', testInfo)
  })

  test('time machine scrubs, replays, bookmarks and investigates a period', async ({ page }, testInfo) => {
    await login(page)
    await setRange(page, '6h')
    await go(page, 'Time Machine', 'Time Machine')
    await expect(page.locator('[data-track]')).toHaveCount(15)
    for (const label of ['CPU', 'Memory', 'Swap', 'Storage', 'Disk I/O', 'Network', 'Processes', 'Containers', 'Services', 'System events', 'Changes', 'Logs', 'Incidents', 'Annotations', 'Recorder availability']) {
      await expect(page.locator('[data-track]').filter({ hasText: label }).first()).toBeVisible()
    }
    // Scrub by clicking the CPU track at ~35% of the viewport.
    const track = page.locator('[data-track="cpu"] > div').nth(1)
    const box = await track.boundingBox()
    expect(box).toBeTruthy()
    await page.mouse.click(box!.x + box!.width * 0.35, box!.y + box!.height / 2)
    await expect(page).toHaveURL(/mode=historical/)
    // Playhead state panel shows nearest sample info.
    await expect(page.getByText('State at playhead').first()).toBeVisible()
    // Add a bookmark at the playhead.
    await page.getByRole('button', { name: 'Bookmark / annotation' }).click()
    await expect(page.getByRole('heading', { name: 'Add bookmark or annotation' })).toBeVisible()
    await page.getByLabel('Label').fill('PW bookmark')
    await page.getByRole('button', { name: 'Save', exact: true }).click()
    await expect(page.getByText('PW bookmark').first()).toBeVisible({ timeout: 10_000 })
    // Investigate selection/view range.
    await page.getByRole('button', { name: 'Investigate this period' }).click()
    await expect(page.getByRole('heading', { name: 'Investigation summary' })).toBeVisible()
    await expect(page.getByText(/Recorded \d+ incident\(s\)/)).toBeVisible()
    await shot(page, 'time-machine-investigate', testInfo)
    await page.getByRole('button', { name: 'Close', exact: true }).last().click()
    // Replay controls: start replay then pause.
    await page.getByRole('button', { name: /^Replay$/ }).first().click()
    await expect(page).toHaveURL(/mode=replay/)
    await expect(page.getByText('Replay', { exact: false }).first()).toBeVisible()
    await page.getByRole('button', { name: /^Pause$/ }).first().click()
    // Keyboard navigation moves the playhead.
    await page.locator('[role="application"]').focus()
    const before = page.url()
    await page.keyboard.press('ArrowRight')
    await expect.poll(() => page.url()).not.toBe(before)
    await shot(page, 'time-machine', testInfo)
  })

  test('incident evidence, cause feedback and jump to timeline', async ({ page }, testInfo) => {
    await login(page)
    await setRange(page, '24h')
    await go(page, 'Incidents', 'Incidents')
    await expect(page.getByText('Filesystem / nearly full').first()).toBeVisible()
    await page.getByRole('button', { name: /Filesystem \/ nearly full/ }).click()
    await expect(page.getByRole('heading', { name: 'Filesystem / nearly full' })).toBeVisible()
    await expect(page.getByText('Suspected contributing factors')).toBeVisible()
    await expect(page.getByText('Scheduled backup activity').first()).toBeVisible()
    await expect(page.getByText('Evidence (', { exact: false }).first()).toBeVisible()
    // Confirm the suggested cause; feedback must persist (idempotent across reruns).
    const feedback = page.getByText(/Operator feedback:/).first()
    if (!(await feedback.isVisible().catch(() => false))) {
      await page.getByRole('button', { name: 'Confirm' }).first().click()
    }
    await expect(feedback).toBeVisible()
    await expect(page.getByText(/confirmed/).first()).toBeVisible()
    await shot(page, 'incident-detail', testInfo)
    // Clicking evidence jumps to its position in the Time Machine.
    await page.getByRole('button', { name: /Filesystem \/ 97\.5% full/ }).click()
    await expect(page.getByRole('heading', { name: 'Time Machine' })).toBeVisible({ timeout: 15_000 })
    await expect(page).toHaveURL(/mode=historical/)
  })

  test('storage explorer shows filesystems, growth, treemap and directories', async ({ page }, testInfo) => {
    await login(page)
    await enterHistoricalDemo(page)
    await go(page, 'Storage', 'Storage')
    await expect(page.getByText('Authorized directories & growth')).toBeVisible()
    await expect(page.getByText('/srv/media').first()).toBeVisible()
    await expect(page.getByText('Storage exhaustion projections')).toBeVisible()
    await expect(page.getByText('Storage treemap').first()).toBeVisible()
    await shot(page, 'storage', testInfo)
  })

  test('all navigation pages render with real data and no crashes @responsive', async ({ page }, testInfo) => {
    test.setTimeout(90_000)
    await login(page)
    await enterHistoricalDemo(page)
    await checkToolbar(page)
    const vp = page.viewportSize()
    const narrow = !!vp && vp.width < 1024
    const nav = async (name: string, heading: string | RegExp) => {
      if (narrow) {
        await page.getByRole('button', { name: 'Open navigation' }).click()
      }
      await page.getByRole('link', { name, exact: true }).first().click()
      await expect(page.getByRole('heading', { name: heading }).first()).toBeVisible({ timeout: 15_000 })
    }
    await nav('Processes', 'Processes')
    await expect(page.getByText('Snapshots are recorded every 15 seconds', { exact: false }).first()).toBeVisible()
    await nav('Containers', 'Containers')
    await expect(page.getByText('media-worker').first()).toBeVisible()
    await nav('Network', 'Network')
    await expect(page.getByText('Aggregate throughput')).toBeVisible()
    await nav('Services', 'Services & uptime')
    await expect(page.getByText('Web Frontend').first()).toBeVisible()
    await nav('Logs', 'Logs')
    await expect(page.getByPlaceholder(/Full-text search/)).toBeVisible()
    await nav('Changes', 'Changes')
    await expect(page.getByText(/Configuration-file monitoring records/)).toBeVisible()
    await nav('Alerts', 'Alerts & notifications')
    await expect(page.getByText('Alert rules').first()).toBeVisible()
    await nav('Reports', 'Reports')
    await expect(page.getByText('Morning briefing').first()).toBeVisible()
    await nav('Servers', 'Servers')
    await expect(page.getByText('DEMO — Media Server (synthetic)').first()).toBeVisible()
    if (narrow) {
      await shot(page, `mobile-servers-${testInfo.project.name}`, testInfo)
    }
  })

  test('first-run setup wizard configures a fresh standalone installation', async ({ page }, testInfo) => {
    const base = process.env.BLACKBOX_E2E_SETUP_URL
    const tokenFile = process.env.BLACKBOX_E2E_SETUP_TOKEN_FILE
    test.skip(!base || !tokenFile, 'requires scripts/e2e.sh setup-wizard server')
    const token = fs.readFileSync(tokenFile!, 'utf8').trim()
    await page.goto(`${base}/setup`)
    await expect(page.getByRole('heading', { name: /Step 1/ })).toBeVisible()
    await page.getByLabel('Setup token').fill(token)
    await page.getByLabel('Administrator username').fill('admin')
    await page.getByLabel('Password (min. 10 characters)').fill('e2e-strong-password-123')
    await page.getByLabel('Confirm password').fill('e2e-strong-password-123')
    await page.getByLabel('Name your BlackBox installation').fill('E2E Production')
    await page.getByRole('button', { name: /Create administrator/ }).click()
    await expect(page.getByRole('heading', { name: /Step 2/ })).toBeVisible({ timeout: 15_000 })
    await expect(page.getByLabel('Installation name')).toHaveValue('E2E Production')
    await page.getByRole('button', { name: 'Continue' }).click()
    await expect(page.getByRole('heading', { name: /Step 3/ })).toBeVisible()
    await page.getByRole('button', { name: 'Continue' }).click()
    await expect(page.getByRole('heading', { name: /Step 4/ })).toBeVisible()
    await page.getByRole('button', { name: 'Continue' }).click()
    await expect(page.getByRole('heading', { name: /Step 5/ })).toBeVisible()
    await page.getByRole('button', { name: 'Continue' }).click()
    await expect(page.getByRole('heading', { name: /Step 6/ })).toBeVisible()
    await page.getByRole('button', { name: 'Skip for now' }).click()
    await expect(page.getByRole('heading', { name: /Step 7/ })).toBeVisible()
    await expect(page.getByText('Recorder connected — live data received')).toBeVisible({ timeout: 30_000 })
    await page.getByRole('button', { name: 'Continue' }).click()
    await expect(page.getByRole('heading', { name: /Step 8/ })).toBeVisible()
    await page.getByRole('button', { name: /Open live dashboard/ }).click()
    await expect(page.getByRole('heading', { name: 'Overview' })).toBeVisible({ timeout: 15_000 })
    await expect(page.getByText('This is an isolated synthetic demo environment')).toHaveCount(0)
    await expect(page.getByText('E2E Production').first()).toBeVisible()
    await expect(page.getByText('CPU utilization')).toBeVisible()
    await shot(page, 'setup-complete', testInfo)
  })

  test('enable master mode, create invitation, and open fleet dashboard', async ({ page }, testInfo) => {
    await login(page)
    await go(page, 'Settings', 'Settings')
    await page.getByRole('tab', { name: 'Fleet' }).click()
    await expect(page.getByText('Fleet role').first()).toBeVisible()
    const enable = page.getByRole('button', { name: 'Enable master mode' })
    if (await enable.isVisible()) {
      await enable.click()
      await expect(page.getByText(/Current role:\s*master/)).toBeVisible({ timeout: 10_000 })
    }
    // Create an invitation and verify the single-use code appears.
    await page.getByLabel(/Invitation note/).fill('Playwright acceptance')
    await page.getByRole('button', { name: 'Generate invitation' }).click()
    await expect(page.getByText('Invitation created — shown once')).toBeVisible()
    const code = await page.locator('span.mono.break-all').filter({ hasText: 'bbinv_' }).first().textContent()
    expect(code || '').toMatch(/^bbinv_/)
    await shot(page, 'settings-fleet', testInfo)
    // Fleet is now in navigation and is the dashboard.
    await page.getByRole('link', { name: 'Fleet', exact: true }).click()
    await expect(page.getByRole('heading', { name: 'Fleet' })).toBeVisible()
    await expect(page.getByText('Reporting hosts')).toBeVisible()
    await expect(page.getByText('Recording coverage')).toBeVisible()
    await expect(page.getByText('DEMO — Media Server (synthetic)').first()).toBeVisible()
    await expect(page.getByText('Combined incident feed')).toBeVisible()
    await shot(page, 'fleet', testInfo)
  })
})
