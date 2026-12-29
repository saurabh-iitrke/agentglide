'use strict'
// Counts visits to this page: that it was opened, how long it was in view, and which link or button was pressed.
// There are no cookies, nothing is kept in your browser, and your address is not stored.
{
  const TO = 'https://komiclabs.dev/api/t'
  const send = (kind, more) => {
    const text = JSON.stringify({ kind, path: location.pathname, width: innerWidth, ...more })
    if (!navigator.sendBeacon?.(TO, text)) fetch(TO, { method: 'POST', mode: 'no-cors', credentials: 'include', keepalive: true, body: text }).catch(() => {})
  }

  let since = 0, held = 0
  const open = () => {
    const q = new URLSearchParams(location.search), utm = ['utm_source', 'utm_medium', 'utm_campaign'].map(k => q.get(k)).filter(Boolean).join('/')
    send('view', { from: document.referrer, ...(utm && { utm }), ...(document.querySelector('[data-missing]') && { missing: true }) })
    since = document.visibilityState === 'visible' ? performance.now() : 0
  }
  // The time counts only while the page is in view. It is sent when you leave or switch away.
  const pause = () => {
    if (since) held += performance.now() - since
    since = 0
    const secs = Math.round(held / 1000)
    if (secs) { send('time', { secs }); held = 0 }
  }
  document.addEventListener('visibilitychange', () => { if (document.visibilityState === 'hidden') pause(); else since = performance.now() })
  addEventListener('pagehide', pause)
  addEventListener('pageshow', e => { if (e.persisted) open() }) // back again with the browser's back button
  if (document.prerendering) document.addEventListener('prerenderingchange', open, { once: true }); else open()

  // A click: the words on the link or button, and where the link goes.
  const words = el => { const copy = el.cloneNode(true); for (const x of copy.querySelectorAll('[aria-hidden=true]')) x.remove(); return copy.textContent.replace(/\s+/g, ' ').trim() }
  document.addEventListener('click', e => {
    const el = e.target instanceof Element && e.target.closest('a, button, summary')
    if (!el) return
    const label = el.dataset.copy ? `Copied ${el.dataset.copy}` : el.getAttribute('aria-label') || words(el)
    send('click', { label: label.slice(0, 80), ...(el.href && { target: el.host === location.host ? el.pathname + el.hash : el.host + el.pathname.replace(/^\/$/, '') }) })
  }, { capture: true })
  // Or the command was copied by hand.
  document.addEventListener('copy', () => { const command = /\b(npx|npm|pip|pipx|uvx)\b.*agentglide\S*/.exec(getSelection().toString()); if (command) send('click', { label: `Copied ${command[0]}`.slice(0, 80) }) })
}
