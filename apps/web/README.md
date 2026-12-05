# @vabobd/web

Next.js 14 PWA shell — the frontend for **vabobd chat**, a 1:1 messenger
web app.

## What this is

A minimal installable PWA shell: root layout, placeholder home page, web
manifest, and a service worker that caches only the static app shell. It
talks to the Go backend in `apps/backend` (API at
`chat-connection.vabobd.top`).

## Run it

From the repo root:

```bash
pnpm install
pnpm dev
```

Or from this directory:

```bash
pnpm install
pnpm dev
```

Then open <http://localhost:3000>.

## Status

The full chat UI is **NOT built yet** — that is the next step. This app
currently ships only the PWA shell and a placeholder page. Icon files
(`public/icons/icon-192.png`, `public/icons/icon-512.png`) are also still
placeholders to be added later.
