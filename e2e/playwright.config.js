// Browser tests: they open the real app in Chromium and use the pages the way
// a person would. Run them with `npm test` in this folder; serve.js builds and
// starts the app first.
const { defineConfig } = require('@playwright/test');
const { addr } = require('./app.js');

module.exports = defineConfig({
  testDir: 'tests',
  globalSetup: './setup.js',
  // One app with one data folder for all the tests, so they take turns.
  workers: 1,
  fullyParallel: false,
  // A test that fails now and then is a bug to find, not something to retry away.
  retries: 0,
  forbidOnly: !!process.env.CI,
  reporter: process.env.CI ? 'list' : [['list'], ['html', { open: 'never' }]],
  use: {
    baseURL: `http://${addr}`,
    // Cards slide around when they move. Without that, the test reads where
    // they ended up instead of catching them halfway.
    reducedMotion: 'reduce',
    viewport: { width: 1400, height: 900 },
    // On a failure, keep a step-by-step recording to look at with
    // `npx playwright show-trace`.
    trace: 'retain-on-failure',
  },
  webServer: {
    command: 'node serve.js',
    url: `http://${addr}/`,
    // The first `go build` on a fresh machine takes a while.
    timeout: 180_000,
    reuseExistingServer: false,
  },
});
