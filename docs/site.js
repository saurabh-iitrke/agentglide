'use strict'

for (const button of document.querySelectorAll('[data-copy]')) {
  button.hidden = false
  button.setAttribute('aria-live', 'polite')
  let reset
  button.onclick = async () => {
    try {
      await navigator.clipboard.writeText(button.dataset.copy)
      button.textContent = 'Copied'
    } catch {
      const range = document.createRange()
      range.selectNodeContents(button.previousElementSibling)
      const selection = getSelection()
      selection.removeAllRanges()
      selection.addRange(range)
      button.textContent = 'Selected'
    }
    clearTimeout(reset)
    reset = setTimeout(() => button.textContent = 'Copy', 1600)
  }
}

const demo = document.querySelector('.demo')
if (demo) {
  const showcase = demo.closest('.showcase')
  const phone = matchMedia('(max-width: 599px)')
  const reduce = matchMedia('(prefers-reduced-motion: reduce)')
  const options = [...demo.querySelectorAll('label')].map((label, index) => {
    const radio = label.control
    const button = document.createElement('button')
    button.className = 'option'
    button.setAttribute('aria-label', label.firstElementChild.textContent)
    button.setAttribute('aria-describedby', label.lastElementChild.id)
    button.append(...label.childNodes)
    button.setAttribute('aria-pressed', radio.checked)
    button.onclick = () => choose(index)
    button.onkeydown = e => {
      const next = {ArrowDown:index+1, ArrowUp:index-1, ArrowLeft:index-1, ArrowRight:index+1,
        Home:0, End:options.length-1}[e.key]
      if (next == null) return
      e.preventDefault()
      const target = options[(next+options.length) % options.length]
      target.click()
      target.focus()
    }
    label.replaceWith(button)
    radio.remove()
    return button
  })

  let selected, panel, screenEl, control, press, controller, film, visible
  let playing, elapsed, last, tick, animation
  const observer = new IntersectionObserver(entries => {
    for (const entry of entries) {
      if (entry.target !== screenEl) continue
      visible = entry.isIntersecting
      schedule()
    }
  })
  function draw(index) {
    if (index === last) return
    last = index
    screenEl.innerHTML = screenSVG(film,index)
    press.textContent = film.frames[index][4]
    const time = film.frames[reduce.matches ? film.still : index][0]
    const tool = film.tools.findLast(([start]) => start <= time)[1]
    if (showcase.dataset.tool !== tool) showcase.dataset.tool = tool
  }
  function advance(now) {
    if (tick != null) elapsed += now-tick
    tick = now
    const frame = elapsed * .03
    let index = last
    while (index+1 < film.frames.length && film.frames[index+1][0] <= frame) index++
    draw(index)
    if (frame < film.duration) animation = requestAnimationFrame(advance)
    else {
      playing = false
      elapsed = 0
      schedule()
    }
  }
  function schedule() {
    cancelAnimationFrame(animation)
    tick = null
    control.textContent = playing ? 'Pause' : 'Play'
    if (film && visible && !document.hidden && playing) animation = requestAnimationFrame(advance)
  }
  function toggle() {
    playing = !playing
    if (playing && !elapsed) draw(0)
    schedule()
  }
  async function load() {
    controller?.abort()
    const {signal} = controller = new AbortController()
    film = null
    elapsed = 0
    last = -1
    playing = !reduce.matches
    control.hidden = true
    press.textContent = ''
    screenEl.replaceChildren()
    schedule()
    try {
      const url = 'scenes/'+panel.dataset.scene+(phone.matches ? 68 : 72)+'.json'
      const response = await fetch(url,{signal})
      if (!response.ok) return
      const data = await response.json()
      if (signal.aborted) return
      film = data
      draw(playing ? 0 : film.still)
      control.hidden = false
      control.onclick = toggle
      schedule()
    } catch (error) {
      // The still remains available if the recording cannot load.
      if (!signal.aborted) screenEl.replaceChildren()
    }
  }
  function choose(index) {
    if (index === selected) {
      if (film && !playing) toggle()
      return
    }
    const initial = selected == null
    selected = index
    observer.disconnect()
    visible = false
    options.forEach((button,i) => button.setAttribute('aria-pressed', i === index))
    panel = options[index].nextElementSibling
    screenEl = panel.querySelector('.screen')
    press = panel.querySelector('.press')
    control = panel.querySelector('button')
    observer.observe(screenEl)
    load()
    if (!initial && matchMedia('(max-width:939px)').matches) {
      options[index].scrollIntoView({block:'nearest'})
      if (screenEl.getBoundingClientRect().bottom > innerHeight) options[index].scrollIntoView()
    }
  }
  document.addEventListener('visibilitychange',schedule)
  phone.addEventListener('change',load)
  reduce.addEventListener('change',load)
  choose(options.findIndex(button => button.getAttribute('aria-pressed')==='true'))
}
