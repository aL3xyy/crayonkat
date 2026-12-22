# Browser tests

These open the real app in Chromium and use the pages the way a person would:
click, drag, press keys, reload. The Go tests check the server. These check
the script inside the pages, which nothing else runs.

`serve.js` builds CrayonKat and starts it on `127.0.0.1:18095` with its own
data folder (`e2e/.run`, emptied at every start), so a test never touches a
real install.

## Set up once

Needs Node.js 24 or newer, on Windows (the Connection page only works there so far).

```sh
cd e2e
npm ci
npx playwright install --only-shell chromium
```

## Run

```sh
cd e2e
npx playwright test              # all of them
npx playwright test --headed     # with the browser on the screen
npx playwright show-trace test-results/<test>/trace.zip   # after a failure
```

`scripts/check.sh` runs them too, once they're set up. CI runs them on every push.

## Writing one

Write the test first and watch it fail, then make it pass. For a test of
something that already works, break that code on purpose for one run: a test
that stays green then can't catch the bug it's meant for.

Check what the app saved, not only what the page shows: reload the page before
the last check.
