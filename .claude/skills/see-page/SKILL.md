---
name: see-page
description: Look at Portolan's pairing page in a real browser. Use after any change to server/page.go or server/page.html, since browsers refuse things that Go tests accept.
---

# See the pairing page

Run a copy with its own name, ports and data, so as not to disturb a Portolan that is in use, then drive it with a
browser in a container (Alpine's `chromium` with `playwright-core` is enough).

Check the page signed out, the list, a code to scan, both languages (`Accept-Language`), light and dark, and the width
of a phone. The console of the browser must stay empty.

## Traps

- **Over plain HTTP, browsers do not send `Sec-Fetch-Site`**, and send `Origin: null` when the page says
  `Referrer-Policy: no-referrer`. Every form was then refused, while the Go tests passed.
- **The page allows no style but its own** (Content-Security-Policy): a `style="…"` attribute is dropped in silence.
- **The page of the code reloads itself** every three seconds, until the phone is paired: nothing on it can be opened or selected
  for longer.
