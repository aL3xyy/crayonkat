// The settings window.
const { test, expect } = require('@playwright/test');

test('the release notes list the versions and fold', async ({ page }) => {
  await page.goto('/admin');
  await page.locator('[popovertarget="settings"]:visible').first().click();
  const pane = page.locator('[data-pane="notes"]');
  test.skip(await pane.locator('details').count() < 2, 'the list starts with v1.0.0');
  await expect(pane).toBeHidden();
  await page.locator('.set-tab', { hasText: 'Release notes' }).click();
  await expect(pane).toBeVisible();
  await expect(page.locator('[data-pane="general"]')).toBeHidden();

  // The newest is open, the others open with a click.
  const versions = pane.locator('details');
  await expect(versions.first().locator('li').first()).toBeVisible();
  await expect(versions.nth(1).locator('li').first()).toBeHidden();
  await versions.nth(1).locator('summary').click();
  await expect(versions.nth(1).locator('li').first()).toBeVisible();

  // A switch in another section loads the window again. What's open stays open.
  await page.locator('.set-tab', { hasText: 'Appearance' }).click();
  const cat = page.getByRole('switch', { name: 'Show the cat' });
  const was = await cat.getAttribute('aria-checked');
  const saved = page.waitForResponse((r) => r.url().endsWith('/admin'));
  await cat.click();
  await saved;
  await expect(cat).toHaveAttribute('aria-checked', was === 'true' ? 'false' : 'true');
  await page.locator('.set-tab', { hasText: 'Release notes' }).click();
  await expect(versions.nth(1).locator('li').first()).toBeVisible();
});
