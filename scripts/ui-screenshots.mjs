// Screenshots of every UI preview state at phone and desktop sizes, into
// web/screenshots/. Runs the Vite dev server itself and drives the installed
// Chrome (no browser download); set CHROME_PATH to use another Chromium.
//
//   make screenshots                 every state
//   make screenshots STATES="plan"   only these (space-separated)
import { mkdir } from 'node:fs/promises'
import path from 'node:path'
import { chromium } from 'playwright-core'
import { createServer } from 'vite'

const root = path.resolve(import.meta.dirname, '..')
const out = path.join(root, 'web/screenshots')
const sizes = {
  phone: { width: 390, height: 844, isMobile: true, hasTouch: true, deviceScaleFactor: 2 },
  desktop: { width: 1280, height: 800, isMobile: false, hasTouch: false, deviceScaleFactor: 1 },
}

/** What the script does in a state before its screenshot, beyond loading it. */
const actions = {
  files: async (page) => {
    await page.getByRole('button', { name: /files/i }).first().click()
    await page.getByRole('tab', { name: /changes/i }).click()
    await page.getByText('retry_test.go').first().waitFor()
  },
  'recently-deleted': async (page) => {
    // On a phone the sidebar is in the drawer.
    const drawer = page.getByRole('button', { name: 'Open threads' })
    if (await drawer.isVisible()) await drawer.click()
    await page
      .getByRole('button', { name: /^recently deleted/i })
      .last()
      .click()
    await page.getByText('Phase 2 eviction test').last().waitFor()
  },
  'usage-meter': async (page) => {
    await page.getByRole('button', { name: /^context /i }).click()
    await page.getByText('Session cost').waitFor()
  },
  'long-composer': async (page) => {
    const text = Array.from(
      { length: 6 },
      (_, i) =>
        `Paragraph ${i + 1}: a long message being written, to see how the box grows as it fills with text that wraps over several lines on both a phone and a desktop.`,
    ).join('\n\n')
    await page.getByRole('textbox').last().fill(text)
  },
}

const server = await createServer({
  configFile: path.join(root, 'vite.config.ts'),
  server: { port: 0, strictPort: false },
  logLevel: 'error',
})
await server.listen()
const base = server.resolvedUrls.local[0]
// In a session pod the image ships Playwright's own headless shell; /dev/shm
// there is the default 64 MB, too small for Chromium.
const browser = await chromium.launch(
  process.env.CHROME_PATH
    ? { executablePath: process.env.CHROME_PATH }
    : process.env.PLAYWRIGHT_BROWSERS_PATH
      ? { args: ['--disable-dev-shm-usage'] }
      : { channel: 'chrome' },
)

try {
  // The state names come from the preview's own index, so this list never drifts.
  const index = await browser.newPage()
  await index.goto(`${base}preview.html`)
  const all = await index.locator('li a').allTextContents()
  await index.close()
  const wanted = process.env.STATES?.split(/\s+/).filter(Boolean) ?? all
  const unknown = wanted.filter((s) => !all.includes(s))
  if (unknown.length)
    throw new Error(`unknown states: ${unknown.join(', ')} (have ${all.join(', ')})`)

  await mkdir(out, { recursive: true })
  for (const [size, viewport] of Object.entries(sizes)) {
    const { width, height, ...device } = viewport
    const context = await browser.newContext({
      viewport: { width, height },
      ...device,
      colorScheme: 'dark',
    })
    for (const state of wanted) {
      const page = await context.newPage()
      await page.goto(`${base}preview.html?state=${state}`)
      await page.waitForLoadState('networkidle')
      await actions[state]?.(page)
      await page.waitForTimeout(300)
      const file = path.join(out, `${state}-${size}.png`)
      await page.screenshot({ path: file })
      console.log(path.relative(root, file))
      await page.close()
    }
    await context.close()
  }
} finally {
  await browser.close()
  await server.close()
}
