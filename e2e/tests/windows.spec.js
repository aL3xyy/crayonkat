// The windows that open over a page.
const { test, expect } = require('@playwright/test');

// The other tests run without animations. These are about them.
test.use({ reducedMotion: 'no-preference' });

// Clicks and then looks at the window in every frame for a second.
async function frames(page, button, window) {
  return page.evaluate(([button, window]) => new Promise((done) => {
    const box = document.querySelector(window), seen = [], start = performance.now();
    document.querySelector(button).click();
    (function look() {
      seen.push(+getComputedStyle(box).opacity);
      if (performance.now() - start < 1000) requestAnimationFrame(look); else done(seen);
    })();
  }), [button, window]);
}

for (const [name, url, button, window] of [
  ['Add server', '/admin/connection', '#add', '#servers-add'],
  ['Test a game', '/admin/connection', '#test', '#game-test'],
  ['Add a DNS server', '/admin/dns', '#dns-new', '#dns-add'],
]) {
  test(`${name} fades in once`, async ({ page }) => {
    await page.request.post('/admin/connection', { form: { on: '1' }, maxRedirects: 0 });
    await page.goto(url);
    await page.waitForTimeout(1500); // The page's own opening animation.
    for (const time of ['first', 'second']) {
      const seen = await frames(page, button, window);
      const back = seen.findIndex((v, i) => i > 0 && v < seen[i - 1] - 0.01);
      expect(back, `${time} time: gets weaker again, ${seen.slice(0, 30).map((v) => v.toFixed(1))}`).toBe(-1);
      expect(seen[0], `${time} time: starts invisible`).toBeLessThan(0.5);
      expect(seen.at(-1), `${time} time: ends visible`).toBe(1);
      // Two frames, so the browser has really taken it away before it opens again.
      await page.locator(window).evaluate((d) => new Promise((done) => {
        d.close();
        requestAnimationFrame(() => requestAnimationFrame(done));
      }));
    }
  });
}
