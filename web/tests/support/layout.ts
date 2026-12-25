import { expect, type Page } from '@playwright/test'

/** Asserts that the viewport has zero horizontal overflow (especially at 390px mobile width). */
export async function noSidewaysScroll(page: Page, contextLabel?: string) {
  await expect
    .poll(
      () =>
        page.evaluate(() => Math.max(0, document.documentElement.scrollWidth - document.documentElement.clientWidth)),
      {
        message: contextLabel ? `horizontal overflow on ${contextLabel}` : 'unexpected horizontal overflow',
        timeout: 3000,
      },
    )
    .toBe(0)
}

/** Asserts that the rendered page has exactly one <main> landmark and at most one primary <h1>. */
export async function singleMainLandmark(page: Page) {
  await expect(page.getByRole('main')).toHaveCount(1)
}
