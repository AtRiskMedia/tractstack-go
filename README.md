# Tract Stack

The agentic web press.

Docs: https://tractstack.org · Hosted: https://tractstack.com

## Install

```bash
curl -fsSL https://get.tractstack.com | bash
```

Choose **1) Quick Install** for a developer copy. Requirements and the production modes are in the docs.

## Repositories

- [`tractstack-go`](https://github.com/AtRiskMedia/tractstack-go): the Go backend
- [`astro-tractstack`](https://github.com/AtRiskMedia/astro-tractstack): the Astro package, editor and StoryKeep
- [`tractstack-docs`](https://github.com/AtRiskMedia/tractstack-docs): the documentation

## Tests

- `make test` runs every test, with the `fts5` build tag and the one test that builds only without it. Run it before every commit.
- `make test-race` runs the same suite under the race detector. Run it before a release and after any change to the caches or the session code.
- `shellcheck` must be installed, or `TestScriptsPassShellcheck` is skipped.

## Licence

`tractstack-go`: O'Saasy (MIT with one condition: no competing hosted service). `astro-tractstack`: MIT. `tractstack-docs`: FSL-1.1-MIT.

Made by [At Risk Media](https://atriskmedia.com).
