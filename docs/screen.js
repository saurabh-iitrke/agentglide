// The player and the no-script stills use the same fixed terminal grid.
function screenSVG(film, index) {
  const {cols, rows, lines, frames} = film
  const [, ids, cx, cy] = frames[index]
  const pad = cols === 72 ? 24 : 12
  const w = cols * 10 + pad * 2, h = rows * 20 + pad * 2
  const bg = '#17181b', fg = '#e6e7e9'
  const color = c => c === 'bg' ? bg : c === 'fg' || !c ? fg : c
  const escape = s => s.replaceAll('&', '&amp;').replaceAll('<', '&lt;').replaceAll('>', '&gt;')
  const rect = (x, y, width, height, fill) =>
    `<rect x="${x}" y="${y}" width="${width}" height="${height}" fill="${fill}"/>`
  const border = { '│':'M5 0v20', '╭':'M5 20v-5q0-5 5-5', '╮':'M0 10q5 0 5 5v5',
    '╰':'M5 0v5q0 5 5 5', '╯':'M0 10q5 0 5-5V0' }
  // Same dot centers and radius as film/shop.html, on a 10 by 20 cell.
  const dots = [[0,0],[0,1],[0,2],[1,0],[1,1],[1,2],[0,3],[1,3]]
  let svg = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 ${w} ${h}" width="${w}" height="${h}" font-family="Menlo,Consolas,monospace" font-size="16.6" style="font-variant-ligatures:none;white-space:pre" xml:space="preserve">`
  svg += rect(0,0,w,h,bg)
  ids.forEach((id, row) => {
    const y = pad + row * 20
    for (const [col, text, , b] of lines[id]) {
      if (b) svg += rect(pad + col*10,y,text.length*10,20,color(b))
    }
    for (const [col, text, c, , style] of lines[id]) {
      if (!text.trim() && !(style & 24)) continue
      const x = pad + col*10, fill = color(c)
      const attrs = (style & 1 ? ' font-weight="bold"' : '') + (style & 2 ? ' opacity=".76"' : '') +
        (style & 4 ? ' font-style="italic"' : '') + (style & 8 ? ' text-decoration="underline"' : '') +
        (style & 16 ? ' text-decoration="line-through"' : '')
      // Join box edges across the line spacing as a terminal does.
      for (const m of text.matchAll(/[─━]+|[│╭╮╰╯●\u2800-\u28ff]|[^\s─━│╭╮╰╯●\u2800-\u28ff]+/gu)) {
        const part = m[0], left = x + m.index*10, width = part.length*10
        if (border[part]) svg += `<path transform="translate(${left},${y})" d="${border[part]}" stroke="${fill}" stroke-width="1.2" fill="none"/>`
        else if (part[0]==='─' || part[0]==='━') svg += rect(left,y+9,width,part[0]==='─'?1.2:2.4,fill)
        else if (part==='●') svg += `<circle cx="${left+5}" cy="${y+10}" r="4" fill="${fill}"/>`
        else if (part >= '\u2800' && part <= '\u28ff') {
          const bits = part.charCodeAt(0) - 0x2800
          dots.forEach(([a,b], i) => {
            if (bits & (1 << i)) svg += `<circle cx="${left + (a ? 7.3 : 2.7)}" cy="${(y + 2.6 + b*4.94).toFixed(2)}" r="2.326" fill="${fill}"${attrs}/>`
          })
        }
        else if (part.trim() || style & 24) svg += `<text x="${left}" y="${y+15.5}" fill="${fill}"${attrs} textLength="${width}" lengthAdjust="spacingAndGlyphs">${escape(part)}</text>`
      }
    }
  })
  if (cx>=0 && cx<cols) svg += rect(pad+cx*10,pad+cy*20,10,19,'#e6e7e9cc')
  return svg + '</svg>'
}
if (typeof module !== 'undefined') module.exports = screenSVG
if (typeof module !== 'undefined' && require.main === module) {
  const fs = require('node:fs')
  const film = JSON.parse(fs.readFileSync(process.argv[2]))
  fs.writeFileSync(process.argv[3],screenSVG(film,film.still))
}
