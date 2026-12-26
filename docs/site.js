// The terminal at the top of the home page: a replay with agentglide's own menus and what the tools showed.
(() => {
  const $ = (s, from = document) => from.querySelector(s)
  const stage = $('.stage'), term = $('.try .term'), screen = $('.try .screen'), foot = $('.try .foot'), board = $('.board'), hint = $('.hint')
  if (!board) return
  const still = matchMedia('(prefers-reduced-motion: reduce)'), touch = matchMedia('(pointer: coarse)').matches
  const ink = s => s.replace(/\{(\w+)\|([^{}]*)\}/g, '<span class="$1">$2</span>') // {dim|text}
  const p = (kind, s) => `<p class="${kind}">${ink(s)}</p>`
  const path = name => `{path|~/.agentglide/handoffs/pairwise-06da35/${name}.md}`

  const tools = {
    claude: {
      name: 'Claude Code', model: 'Opus 5.6 · medium', left: 98, colour: '#f69262',
      input: '<div class="input"><span class="dim">❯</span></div><p class="mode"><span class="violet">⏵⏵ accept edits on</span> <span class="dim">(shift+tab to cycle)</span></p>',
    },
    codex: {
      name: 'Codex', model: 'GPT-6-Luna · xhigh', left: 89, colour: '#55d0a0',
      head: p('', '{blue|&gt;_} <b>OpenAI Codex</b> {dim|(v0.180.0-alpha.5.1)}<br>{dim|&nbsp;&nbsp;&nbsp;~/workspace/pairwise}'),
      input: '<div class="input box"><b>›</b> <span class="dim">Ask Codex to do anything</span></div>',
    },
    agy: {
      name: 'Antigravity', model: 'Gemini Neon · high', left: 64, colour: '#7ab6f6',
      head: p('', '{blue|Antigravity CLI 1.6.4}<br>{dim|Gemini Neon (High)}<br>{dim|~/workspace/pairwise}'),
      input: '<div class="input"><span class="blue">&gt;</span></div><p class="mode"><span class="dim">? for shortcuts</span></p>',
    },
  }

  // What a tool shows, part by part, and the line below the keys. from is the tool that worked before.
  const carryOn = from => `Carry on from ${from}: Now add discount codes: ten percent off with HELLO10.<br><br>Read ${path('1225-101429-work')} first. It says what I asked for, what is done and what comes next.`
  const plays = {
    limit: { parts: () => [screen.innerHTML], hint: 'It goes on by itself at 12:28. Or press ctrl + space.' },
    codexCarriesOn: {
      hint: 'Codex knows what is done, and does the next step.',
      parts: from => [
        tools.codex.head + p('ask box', carryOn(from)),
        p('li small-dot', 'I read where the work stands first.<br>{dim|&nbsp;&nbsp;▸ Read 1225-101429-work.md}'),
        p('li small-dot', 'The codes are ready. Next come the checkout, then the cart page.'),
        p('li small-dot', '<b>Added</b> src/discount.js ({green|+7} {red|-0})') +
          `<pre class="diff">${ink("{dim|1} +{blue|import} { codes } {blue|from} {yellow|'./codes.js'};\n{dim|2} +\n{dim|3} +{dim|// The server works out the price.}")}</pre>`,
      ],
    },
    agyCarriesOn: {
      hint: 'Antigravity knows what is done, and does the next step.',
      parts: from => [
        tools.agy.head + p('ask agy', carryOn(from)),
        p('li ok', '{yellow|Explored} 2 files (1225-101429-work.md, codes.js)'),
        p('in', 'The codes are ready. Next come the checkout, then the cart page.'),
        p('li ok', '{yellow|Ran} (npm test)'),
      ],
    },
    claudeIsBack: {
      hint: 'It knows what has changed since. Now try ctrl + space.',
      parts: from => [
        p('ask', `You are back. ${from} went on with this while you were away.<br><br>Read ${path('1225-122806-since')} first: what I asked for since then and what has changed. Then do the next step.`),
        p('in dim', 'Read <b>1</b> file'),
        p('li', `The checkout takes codes now, ${from} has added that. The cart page is next.`),
        p('li ok', '<b>Update</b>(<u>src/views.js</u>)') +
          `<pre>${ink('{dim|⎿}  Added <b>3</b> lines\n   {dim|61 +} &lt;label&gt;Discount code\n   {dim|62 +}   &lt;input name={yellow|"code"}&gt;\n   {dim|63 +} &lt;/label&gt;')}</pre>`,
      ],
    },
    codexChecks: {
      hint: "A second opinion: GPT finds a bug in Claude's code.",
      parts: () => [
        tools.codex.head + p('ask box', "Check the changes in this folder for mistakes. Don't change any file."),
        p('', '{blue|▸ Worked for 3m 13s}'),
        p('li small-dot', 'I found three issues, most serious first:') +
          p('in', '{red|1. [P1, when a real payment provider is connected] An uncertain payment result is treated as a confirmed decline.} A provider timeout could happen after it took payment, leaving the order marked declined.'),
      ],
    },
    agyMakesPhotos: {
      hint: 'The right model for the job: Gemini makes the photos.',
      parts: () => [
        tools.agy.head + p('ask agy', "Make the six product photos. Each shows one whole shoe from the side, no logos: the shoe in its tile's colour, the background in the colour of the tile's text."),
        p('li ok', '{yellow|Explored} 1 file (1225-095439-work.md)') + p('li ok', '{yellow|Ran} (mkdir -p ~/workspace/pairwise/public/photos)'),
        p('li ok', '{yellow|Spawned} 6 subagents') +
          p('in', "Generating all six sneaker product photos in parallel using each model's tile colour for the shoe and text colour for the background."),
      ],
    },
  }

  let here = 'claude', last = null, card = $('.try .card'), timers = []
  let limited = true, back = false // Claude Code is at its limit; the limit has ended, and it waits for the user
  const at = { claude: 'limit' }, seen = {}
  const later = (ms, then) => timers.push(setTimeout(then, still.matches ? Math.min(ms, 1500) : ms))
  const say = text => { hint.textContent = text }
  const other = () => back && here !== 'claude' ? 'claude' : last // where the second press goes

  // agentglide's line at the bottom, the clock, and what the doors say
  function status() {
    const bar = '  <span class="dim">│</span>  ', twice = does => `<b>ctrl + space + space</b><span class="wide"> <span class="dim">${does}</span></span>`
    const beside = (t, how, tone) => `<span class="dot ${t}">●</span> <span class="${tone}">${tools[t].name} ${how}</span>`
    foot.innerHTML = back && here !== 'claude' ? beside('claude', 'is back', 'yellow') + bar + twice('to go on')
      : last && !(limited && last === 'claude') ? beside(last, 'is open', 'dim') + bar + twice('to go back')
      : `<span class="wide"><b class="name">agentglide</b>  </span>${here === 'claude' && limited ? 'limit reached' : tools[here].left + '% usage left'}${bar}<b>ctrl + space</b> <span class="dim">menu</span>`
    $('.try time').textContent = limited ? '10:14' : '12:28'
    $('.door.claude small').textContent = limited ? 'limit reached' : back ? 'is back' : tools.claude.left + '% left'
  }

  function show() {
    const id = at[here], play = plays[id], parts = play.parts(tools[last || 'codex'].name), pause = still.matches ? 0 : 900
    timers.forEach(clearTimeout); timers = []
    say(play.hint); status()
    if (id === 'limit') {
      screen.innerHTML = start
      later(4200, limitEnds)
      return
    }
    screen.innerHTML = `<div class="said"></div>${tools[here].input}`
    const said = $('.said', screen), add = html => said.insertAdjacentHTML('beforeend', html)
    parts.forEach((html, i) => i && !seen[id] ? later(i * pause, () => add(html)) : add(html))
    if (limited) later((seen[id] ? 1 : parts.length) * pause + 1500, limitEnds)
    seen[id] = true
  }

  function limitEnds() {
    limited = false
    if (here === 'claude') {
      $('.said', screen).insertAdjacentHTML('beforeend', p('li', 'The checkout takes codes now. The cart page is next.'))
      start = screen.innerHTML
    } else back = true
    status()
    if (card) menu()
    else say(here === 'claude' ? 'Claude Code went on by itself. Now try ctrl + space.' : `Claude Code is back. ${touch ? 'Tap the keys twice.' : 'Hold ctrl and press space twice.'}`)
  }

  function visit(t) {
    shut()
    if (t === here) return say(plays[at[here]].hint)
    if (t === 'claude') {
      if (back) { at.claude = 'claudeIsBack'; back = false }
    } else at[t] ||= t + (limited || back ? 'CarriesOn' : t === 'codex' ? 'Checks' : 'MakesPhotos')
    last = here; here = t
    stage.dataset.in = t
    $('meta[name=theme-color]').content = tools[t].colour
    show()
  }

  // The menu
  function shut() {
    stage.classList.add('moved')
    if (card?.contains(document.activeElement)) board.focus({ preventScroll: true })
    card?.remove(); card = null
    term.classList.remove('asks')
  }
  function mark(row) {
    card.querySelectorAll('.row').forEach(r => r.classList.toggle('on', r === row))
    row.focus({ preventScroll: true })
  }
  function menu() {
    shut()
    const spent = t => t === 'claude' && limited, first = other() || Object.keys(tools).find(t => t !== here && !spent(t))
    const row = t => {
      const o = tools[t], note = t === here ? 'you are here' : t === 'claude' && back ? 'is back' : at[t] && !spent(t) ? 'is open' : o.model
      return `<button type="button" class="row ${t}" data-to="${t}"><b>${o.name}</b><span class="${note === 'is back' ? 'yellow' : 'dim'}">${note}</span>${spent(t) ? '<span class="dim">back at 12:28</span>' : `<span class="left" style="--left: ${o.left}%">${o.left}%</span>`}</button>`
    }
    term.insertAdjacentHTML('beforeend', `<div class="card tools" role="group" aria-label="Choose a tool"><p class="title"><b>Choose a tool</b><span class="dim">usage left</span></p><div class="rows">${Object.keys(tools).map(row).join('')}</div><p class="help"><b>↑ ↓</b> <span class="dim">move</span>  <b>enter</b> <span class="dim">choose</span>  <b>esc</b> <span class="dim">close</span></p></div>`)
    card = $('.try .card'); term.classList.add('asks'); mark($(`[data-to=${first}]`, card))
    say(other() ? `${touch ? 'Tap the keys' : 'Press space'} again for ${tools[other()].name}, or choose a tool.` : 'Choose a tool.')
  }
  function press() { // ctrl + space
    if (!card?.classList.contains('tools')) menu()
    else visit(other() || here)
  }
  function away() { shut(); show(); board.focus({ preventScroll: true }) }

  let start = screen.innerHTML
  term.addEventListener('click', e => {
    const row = e.target.closest('.row')
    if (row) row.dataset.to ? visit(row.dataset.to) : away()
  })
  board.addEventListener('click', press)
  document.querySelectorAll('.door button').forEach(b => b.addEventListener('click', () => visit(b.dataset.to)))
  addEventListener('keydown', e => {
    const box = term.getBoundingClientRect(), inView = box.bottom > 80 && box.top < innerHeight - 80
    if (e.key === 'Control') board.classList.add('ctrl')
    if (e.ctrlKey && e.code === 'Space' && inView) {
      e.preventDefault()
      if (!e.repeat) { board.classList.add('space'); press() }
    } else if (card && e.target.closest('.try')) {
      const rows = [...card.querySelectorAll('.row')], on = rows.findIndex(r => r.classList.contains('on')), by = { ArrowDown: 1, ArrowUp: -1 }[e.key]
      if (by) { e.preventDefault(); mark(rows[(on + by + rows.length) % rows.length]) }
      if (e.key === 'Escape') away()
    }
  })
  addEventListener('keyup', e => {
    if (e.code === 'Space' && board.classList.contains('space')) e.preventDefault() // or it would press the button as well
    if (e.key === 'Control' || e.code === 'Space') board.classList.remove('space')
    if (e.key === 'Control') board.classList.remove('ctrl')
  })
  addEventListener('blur', () => board.classList.remove('ctrl', 'space'))
  document.addEventListener('touchstart', () => {}, { passive: true }) // lets keys go down under a finger on iPhones
})()

document.querySelectorAll('[data-copy]').forEach(b => {
  if (!navigator.clipboard) return
  b.hidden = false
  b.addEventListener('click', async () => {
    await navigator.clipboard.writeText(b.dataset.copy)
    b.textContent = 'Copied'
    setTimeout(() => { b.textContent = 'Copy' }, 2000)
  })
})

// The shop with and without photos
document.querySelectorAll('.slide input').forEach(i => i.addEventListener('input', () => i.closest('.slide').style.setProperty('--at', i.value + '%')))

document.querySelectorAll('.film').forEach(f => {
  const video = f.querySelector('video'), play = f.querySelector('button')
  video.controls = false
  play.hidden = false
  play.addEventListener('click', () => { play.hidden = true; video.controls = true; video.play(); video.focus() })
})
