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

test('the common questions open and close, and stay open when a switch is used', async ({ page }) => {
  await page.goto('/admin');
  await page.locator('[popovertarget="settings"]:visible').first().click();
  const pane = page.locator('[data-pane="questions"]');
  await expect(pane).toBeHidden();
  await page.locator('.set-tab', { hasText: 'Questions' }).click();
  await expect(pane).toBeVisible();
  await expect(page.locator('[data-pane="general"]')).toBeHidden();

  const alerts = pane.locator('details', { hasText: 'When does CrayonKat send an alert?' });
  const answer = alerts.locator('p').first();
  await expect(answer).toBeHidden();
  await alerts.locator('summary').click();
  await expect(answer).toBeVisible();
  await expect(answer).toContainText('two failed checks in a row');
  await expect(alerts.locator('p').last()).toContainText('false alarms');

  await page.locator('.set-tab', { hasText: 'Appearance' }).click();
  const cat = page.getByRole('switch', { name: 'Show the cat' });
  for (const now of ['false', 'true']) {
    const saved = page.waitForResponse((r) => r.url().endsWith('/admin'));
    await cat.click();
    await saved;
    await expect(cat).toHaveAttribute('aria-checked', now);
  }
  await page.locator('.set-tab', { hasText: 'Questions' }).click();
  await expect(answer).toBeVisible();
  await alerts.locator('summary').press('Enter');
  await expect(answer).toBeHidden();
});

for (const width of [1400, 700, 380]) {
  test(`every section and every answer fits, ${width} wide`, async ({ page }) => {
    await page.setViewportSize({ width, height: 760 });
    await page.goto('/admin');
    await page.locator('[popovertarget="settings"]:visible').first().click();
    await page.locator('.set-tab', { hasText: 'Questions' }).click();
    await page.evaluate(() => document.querySelectorAll('[data-pane=questions] details').forEach((d) => { d.open = true; }));
    const wide = await page.evaluate(() => [...document.querySelectorAll('.set-nav, .set-main, .set-tab, [data-pane=questions] *')]
      .filter((el) => el.scrollWidth > el.clientWidth + 1 && getComputedStyle(el).display !== 'inline').map((el) => el.className || el.tagName));
    expect(wide).toEqual([]);
  });
}
