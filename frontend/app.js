// Read only: the notes as they are, nothing to change here.
const list = document.getElementById('list')
const title = document.getElementById('title')
const when = document.getElementById('when')
const doc = document.getElementById('doc')

const esc = (s) => String(s ?? '').replace(/[&<>"']/g, (c) => `&#${c.charCodeAt(0)};`)

// Enough markdown for headings, bullets, bold and inline code. The text is
// escaped first, so nothing in a note can turn into markup of its own.
function render(markdown) {
  const lines = esc(markdown).split('\n')
  let html = ''
  let inList = false
  const close = () => {
    if (inList) html += '</ul>'
    inList = false
  }
  for (const raw of lines) {
    const line = raw
      .replace(/\*\*(.+?)\*\*/g, '<strong>$1</strong>')
      .replace(/`([^`]+)`/g, '<code>$1</code>')
    const heading = line.match(/^(#{1,6})\s+(.*)$/)
    const bullet = line.match(/^\s*[-*]\s+(.*)$/)
    if (heading) {
      close()
      html += `<h3>${heading[2]}</h3>`
    } else if (bullet) {
      if (!inList) html += '<ul>'
      inList = true
      html += `<li>${bullet[1]}</li>`
    } else if (line.trim() === '') {
      close()
    } else {
      close()
      html += `<p>${line}</p>`
    }
  }
  close()
  return html
}

const local = (stamp) =>
  stamp ? new Date(stamp.replace(' ', 'T') + 'Z').toLocaleString('de-DE', { dateStyle: 'short', timeStyle: 'short' }) : ''

async function api(path) {
  const response = await fetch('/api' + path)
  // A note that was never written is a 404 here, which is not an error to show.
  if (response.status === 404) return { markdown: '', updated_at: '' }
  if (!response.ok) throw new Error(response.statusText)
  return response.json()
}

function show(button, label, note) {
  for (const other of list.querySelectorAll('button')) other.classList.remove('on')
  button.classList.add('on')
  title.textContent = label
  when.textContent = note.updated_at ? local(note.updated_at) : ''
  if (!note.markdown) {
    doc.className = 'muted'
    doc.textContent = 'Noch nichts geschrieben.'
    return
  }
  doc.className = ''
  doc.innerHTML = render(note.markdown)
}

function entry(label, chars, load) {
  const button = document.createElement('button')
  button.innerHTML = `${esc(label)}<span>${chars ? Math.round(chars / 100) / 10 + 'k' : '–'}</span>`
  button.onclick = async () => {
    try {
      show(button, label, await load())
    } catch (err) {
      doc.className = 'muted'
      doc.textContent = err.message
    }
  }
  return button
}

async function start() {
  const [rules, modules] = await Promise.all([api('/rules'), api('/modules')])

  list.append(entry('Regeln', rules.markdown.length, () => api('/rules')))
  const first = list.querySelector('button')

  for (const m of modules) {
    const group = document.createElement('div')
    group.className = 'group'
    group.textContent = m.module
    list.append(group)
    list.append(entry('meine', m.mine_chars, () => api(`/modules/${encodeURIComponent(m.module)}/mine`)))
    list.append(entry('KI', m.ai_chars, () => api(`/modules/${encodeURIComponent(m.module)}/ai`)))
  }

  first.click()
}

start().catch((err) => {
  doc.className = 'muted'
  doc.textContent = err.message
})
