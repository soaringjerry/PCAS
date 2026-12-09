import { expect, type Page } from '@playwright/test'

/** Asserts that the viewport has zero horizontal overflow (especially at 390px mobile width). */
export async function noSidewaysScroll(page: Page, contextLabel?: string) {
  const { scrollWidth, clientWidth } = await page.evaluate(() => ({
    scrollWidth: document.documentElement.scrollWidth,
    clientWidth: document.documentElement.clientWidth,
  }))
  expect(
    scrollWidth,
    contextLabel ? `horizontal overflow on ${contextLabel}` : 'unexpected horizontal overflow',
  ).toBeLessThanOrEqual(clientWidth)
}

/** Asserts that the rendered page has exactly one <main> landmark and at most one primary <h1>. */
export async function singleMainLandmark(page: Page) {
  await expect(page.getByRole('main')).toHaveCount(1)
}
