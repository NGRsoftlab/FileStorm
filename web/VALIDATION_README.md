# Validation frontend integration

New files only: `validation.html`, `validation.js`, `validation.css`, this document. Existing files are unchanged. The page reuses the existing local `play.svg`, `save.svg`, `refresh-cw.svg`, and `trash-2.svg` icons. No new dependencies, CDN, demo data, or browser-side credential storage.

Integration was subsequently completed by the parent task: `assets.go` embeds all three files and serves `/validation` and `/validation/`; `index.html` includes the navigation below. Do not insert these a second time. The snippets remain here as the exact integration reference.

## Embed and route (backend owner)

Append `validation.html validation.js validation.css` to the existing `//go:embed` directive in `web/assets.go`. The existing embedded file server will then serve `/validation.js` and `/validation.css`.

Inside the returned HTTP handler, before `files.ServeHTTP(w, r)`, insert:

```go
if r.URL.Path == "/validation" || r.URL.Path == "/validation/" {
    page, err := assets.ReadFile("validation.html")
    if err != nil {
        http.Error(w, "validation page unavailable", http.StatusInternalServerError)
        return
    }
    w.Header().Set("Content-Type", "text/html; charset=utf-8")
    fmt.Fprint(w, string(page))
    return
}
```

The existing `Cache-Control: no-store` applies to the page and assets. Register `/api/v1/validation/*` before the frontend catch-all. Serve page and API on the same origin; use HTTPS outside local development.

## Navigation insertion markup

Optional navigation for the existing generation page's header (do not load validation.js there):

```html
<nav class="app-navigation" aria-label="Разделы">
  <a href="/" aria-current="page">Генерация</a>
  <a href="/validation">Валидация</a>
</nav>
```

The standalone page already includes both links and selects “Валидация”. Its CSS is scoped to `.validation-app` and does not require `styles.css` or `app.js`.

## API assumptions

- All requests use `/api/v1/validation`, native same-origin fetch and cookie credentials. No Authorization header, token persistence, credentials in URLs, manual Origin header, or client-created session cookie. POST `/session` sends `{token}`; the server must issue an HttpOnly cookie, with appropriate Secure, SameSite and Path attributes. GET checks it; DELETE expires it. Session HTTP 503 displays the disabled-auth message. HTTP 401 clears protected UI; HTTP 403 reports the server error. JSON errors use `{error}`.
- Config GET supplies the complete non-secret config and `has_password`, `has_private_key`, `has_passphrase`. PUT accepts the specified config fields, preserving blank secrets; it may return JSON or an empty successful response. The client re-reads GET after saving. Secret deletion is intentionally not offered by this contract.
- Bounds: workers 1–4, max_file_mb 1–256, interval_seconds 10–86400, settle_seconds 1–300, timeout_seconds 5–300; port 1–65535. All numeric inputs are integers. OOXML values: `Office2007`, `Office2010`, `Office2013`, `Office2016`, `Office2019`, `Office2021`, `Microsoft365`.
- `/status` returns the specified status object; `/results` returns an unwrapped array. Filters and 50-row pagination are client-side. Each `checks` entry renders separately, retaining validator, version, profile, status and details. `/export` downloads the server's complete CSV, not the current client filter.
- POST `/scan`, `/cancel`, `/retry` accept asynchronous work; `/retry` sends `{id}` and does not claim the recheck is already complete. HTTP 409 reports a conflict and refreshes state. POST `/test` sends no form data: only saved config is tested. POST `/fingerprint` sends only `{host,port}`, never SSH credentials. It displays the handshake value but never applies or saves it. Editing the host, port or pinned SHA256 requires an explicit independent-verification checkbox before saving. The server must enforce the pinned key on SSH operations.
- `invalid` is explicitly described in details as failure under the selected profile, not proof of file damage. `source_status=not_checked` means unknown original validity. `generator_pdfcpu_strict` is identified as a separate, non-comparable generator profile. Missing `source_task_id` is not interpreted as proof of external origin: the ledger covers new tasks only. No before/after validity inference is made.
- Status/results refresh sequentially every five seconds, without overlapping polling cycles. Requests have abort/timeout handling; hidden tabs pause polling and show a stale-state warning on return until a refresh succeeds. Mutations pause polling. Settings are never overwritten by polling. Only the selected tab is saved to localStorage.

No remote SSH connection or external validation server is needed for frontend verification. A running production URL requires the backend embedding/route changes above, intentionally outside this frontend-only change.

## Verification

`node --check web/validation.js` passes. An isolated Chromium run against a temporary loopback API fixture passed 52 requests covering HttpOnly session login/logout/expiry/503, native Origin, settings and secret preservation, all seven Office versions, folders, bounds, independent pin confirmation, saved-config connection testing, filtering/pagination, per-version details, source semantics, text escaping, CSV, retry, scan/cancel/409, unavailable workers, offline recovery, and non-overlapping polling. Screenshots verified 1440px desktop and 390px/320px mobile layouts without page overflow. No external API or SSH server was contacted. Test fixtures are not included in the application files.
