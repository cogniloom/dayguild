# Dayguild documentation

The [online manual](https://dayguild.com/docs/) uses Docusaurus in docs-only mode. There is no blog, external search provider, tracking script or hosted runtime. The production build supplies a local full-text index and one HTML document per route.

## Build and preview

From the repository root, use Node 22 or 24, npm and Python 3.11 or newer.

```sh
npm ci --prefix docs/site --ignore-scripts --no-audit
python3 comparisons/build.py
npm --prefix docs/site run publish-docs
python3 tests/marketing.py
python3 -m http.server 8800 --bind 127.0.0.1 --directory marketing
```

Open [the local quickstart](http://127.0.0.1:8800/docs/). Search for “Codex is missing or damaged” and follow the first result. On a narrow viewport check the menu, search, a code block and an enlarged screenshot. Search is built only by the optimized build. For an editing preview use `npm --prefix docs/site start`. Restart after changing source files to regenerate the content.

## Edit a page

1. Edit a procedure in `pages/` or the shared reference sections in `../manual/`. The sidebar in `navigation.json` controls order and labels. Keep published slugs and heading IDs stable.
2. The preparation step assembles the reference topics and illustrations by heading. Update the mapping in `prepare.py` when a source heading changes. Use [the screenshot capture procedures](../tools/README.md#updating-the-screenshots) with synthetic data.
3. Edit product file mappings in `comparisons/transfers.json` at the repository root. The app, migration pages and downloadable samples share this source. Run the transfer tests after changing it.
4. Rebuild, check the page on mobile and desktop, and commit only sources. The build rejects broken internal links, missing pages in search, inline scripts outside the known initialization step and preview links in production assets.

## Serve the site

Serve the generated `marketing/` tree with directory indexes and HTTPS. Preserve the `/docs/` prefix and its assets. A fresh request for any chapter must return that chapter’s HTML. The release workflow includes the documentation in the website archive. The build uses same-origin scripts and assets, including search workers, and requires no third-party cookies. The `publish-docs` command updates local files only. It never uploads data.
