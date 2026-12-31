const get = id => document.getElementById(id)
const labels = { ok: 'OK', warn: 'Warnung', paused: 'Pausiert' }
const colors = ['#00887c', '#7162d6']
const devices = exampleDevices()
const modal = get('modal')
const collapsed = new Set()
let device = devices[0]
let sensor = device.sensors[0]
let hours = 24

function escapeHTML(value) {
  return String(value).replaceAll('&', '&amp;').replaceAll('<', '&lt;')
    .replaceAll('>', '&gt;').replaceAll('"', '&quot;').replaceAll("'", '&#39;')
}

function format(channel) {
  return `${channel.current.toLocaleString('de-DE')} ${channel.unit}`
}

function badge(item) {
  const state = sensorState(item)
  return `<span class="badge ${state}">${labels[state]}</span>`
}

function renderTree() {
  const query = get('search').value.trim().toLowerCase()
  const groups = new Set(devices.map(item => item.group))
  const tree = get('tree')
  tree.replaceChildren()
  for (const group of groups) {
    const matches = devices.filter(item => item.group === group &&
      `${item.name} ${item.address}`.toLowerCase().includes(query))
    if (!matches.length) continue
    const expanded = !!query || !collapsed.has(group)
    const heading = document.createElement('button')
    heading.className = 'group'
    heading.setAttribute('aria-expanded', expanded)
    heading.textContent = `${expanded ? '⌄' : '›'}  ${group}  (${matches.length})`
    heading.onclick = () => {
      if (query) get('search').value = ''
      if (expanded) collapsed.add(group)
      else collapsed.delete(group)
      renderTree()
    }
    tree.append(heading)
    if (!expanded) continue
    for (const item of matches) {
      const button = document.createElement('button')
      const states = item.sensors.map(sensorState)
      const state = !states.length ? 'emptyDevice' : states.includes('warn') ? 'warn' : states.includes('ok') ? 'ok' : 'paused'
      button.innerHTML = `<i class="dot ${state}"></i>${escapeHTML(item.name)}<small>${item.sensors.length}</small>`
      button.setAttribute('aria-current', item === device)
      button.onclick = () => {
        device = item
        sensor = item.sensors[0]
        document.body.classList.remove('menu')
        render()
        window.scrollTo(0, 0)
      }
      tree.append(button)
    }
  }
  if (!tree.childElementCount) tree.textContent = 'Keine Geräte gefunden.'
}

function chart(series, small = false) {
  const height = small ? 28 : 172
  const width = small ? 100 : 900
  const maximum = Math.max(...series.flatMap(channel => channel.values))
  const limit = series[0].unit === '%' ? 100 : maximum === 1 ? 1 : Math.ceil(maximum * 1.08)
  const grid = small ? '' : [0, 1, 2, 3, 4].map(step =>
    `<path stroke="#e5eaf0" stroke-dasharray="4 4" d="M0 ${step * height / 4}h${width}"/>`).join('')
  const curves = series.map(({ values }, index) => {
    const points = values.map((value, position) =>
      `${position * width / (values.length - 1)},${(height - value * height / limit).toFixed(2)}`).join(' ')
    const fill = small ? '' : `<defs><linearGradient id="fade${index}" x2="0" y2="1">
      <stop stop-color="${colors[index]}" stop-opacity=".18"/>
      <stop offset="1" stop-color="${colors[index]}" stop-opacity=".01"/>
      </linearGradient></defs>
      <polygon points="0,${height} ${points} ${width},${height}" fill="url(#fade${index})"/>`
    return `${fill}<polyline fill="none" stroke="${colors[index]}" stroke-width="${small ? 1.4 : 2}"
      vector-effect="non-scaling-stroke" stroke-linejoin="round" points="${points}"/>`
  }).join('')
  const plot = `<svg aria-hidden="true" viewBox="0 0 ${width} ${height}" preserveAspectRatio="none">${grid}${curves}</svg>`
  if (small) return plot
  const ticks = [1, 0.75, 0.5, 0.25, 0]
  const scale = ticks.map(tick => `<span>${(limit * tick).toLocaleString('de-DE')}</span>`).join('')
  const time = ticks.map(tick => `<span>${tick ? '−' + (tick * hours >= 1 ? tick * hours + ' h' : tick * hours * 60 + ' min') : 'Jetzt'}</span>`).join('')
  return `<div class="chart"><div class="scale">${scale}</div>${plot}<div class="time">${time}</div></div>`
}

function renderDetail() {
  const detail = get('detail')
  if (!sensor) {
    detail.innerHTML = '<div class="empty"><h2>Noch keine Sensoren</h2>Wähle „Sensor hinzufügen“, um den ersten Verlauf zu sehen.</div>'
    return
  }
  const definition = catalog[sensor.type]
  const channels = readings(sensor, hours)
  const ranges = [1, 24, 168].map(value =>
    `<button aria-pressed="${value === hours}" data-hours="${value}">${value === 168 ? '7 Tage' : value + ' Std.'}</button>`).join('')
  const legend = channels.map((channel, index) =>
    `<div><span><i style="background:${colors[index]}"></i>${channel.label}</span>
      <strong>${definition.binary ? 'Ja' : format(channel)}</strong></div>`).join('')
  detail.innerHTML = `<div class="row"><div><small>${definition.group} · ${sensor.interval} s</small>
    <h2>${escapeHTML(sensorName(sensor))} ${badge(sensor)}</h2></div>
    <div class="ranges">${ranges}</div></div>
    <div class="legend">${legend}</div>
    ${chart(channels)}
    <div class="actions">
      <small>${sensor.paused ? 'Pausiert · letzter Verlauf' : sensorState(sensor) === 'warn' ? 'Warnschwelle von 80 % überschritten' : 'Simulierter Verlauf'}</small>
      <button id="pause">${sensor.paused ? 'Fortsetzen' : 'Pausieren'}</button>
      <button id="remove">Entfernen</button>
    </div>`
  detail.querySelectorAll('[data-hours]').forEach(button => {
    button.onclick = () => {
      hours = Number(button.dataset.hours)
      renderDetail()
    }
  })
  get('pause').onclick = () => {
    sensor.paused = !sensor.paused
    render()
  }
  get('remove').onclick = () => {
    if (!confirm(`Sensor „${sensorName(sensor)}“ entfernen?`)) return
    device.sensors.splice(device.sensors.indexOf(sensor), 1)
    sensor = device.sensors[0]
    render()
  }
}

function render() {
  renderTree()
  get('path').textContent = 'Geräte   /   ' + device.group
  get('device').innerHTML = `<div><h1>${escapeHTML(device.name)}</h1>
    <span>${escapeHTML(device.address)}</span></div>
    <button class="primary" id="addSensor">＋ Sensor hinzufügen</button>`
  get('addSensor').onclick = showCatalog
  renderDetail()
  const list = get('list')
  list.hidden = !device.sensors.length
  list.innerHTML = `<h2>Sensoren (${device.sensors.length})</h2>
    <div class="sensor headings"><span>Sensor</span><span>Status</span><span>Letzter Wert</span><span>24 Stunden</span><span>Intervall</span></div>`
  for (const item of device.sensors) {
    const button = document.createElement('button')
    const channels = readings(item)
    const definition = catalog[item.type]
    button.className = 'sensor'
    button.setAttribute('aria-pressed', item === sensor)
    button.innerHTML = `<span>${escapeHTML(sensorName(item))}<small>${definition.group}</small></span>
      ${badge(item)}<span>${definition.binary ? 'Aktiv' : channels.map(format).join(' / ')}</span>
      <span>${chart(channels, true)}</span><span>${item.interval} s</span>`
    button.onclick = () => {
      sensor = item
      render()
      get('device').scrollIntoView({block: 'start'})
    }
    list.append(button)
  }
}

function showDialog(title, body) {
  modal.innerHTML = `<div class="row"><h2 id="modalTitle">${escapeHTML(title)}</h2>
    <button id="close" aria-label="Schließen">×</button></div>${body}`
  get('close').onclick = () => modal.close()
  if (!modal.open) modal.showModal()
  modal.querySelector('input, select, .choice')?.focus()
}

function showDeviceForm() {
  showDialog('Gerät hinzufügen', `<form>
    <label>Gerätename<input name="name" required pattern=".*\\S.*" maxlength="64" placeholder="Webserver 02"></label>
    <label>IP-Adresse oder DNS-Name<input name="address" required maxlength="253" pattern="\\S+" placeholder="192.0.2.42"></label>
    <label>Gruppe<input name="group" list="groups" required pattern=".*\\S.*" maxlength="48" value="${escapeHTML(device.group)}"></label>
    <datalist id="groups">${Array.from(new Set(devices.map(item => item.group)), name => `<option value="${escapeHTML(name)}"></option>`).join('')}</datalist>
    <small>Demo · Bitte nur Beispieldaten verwenden.</small>
    <div class="actions"><button value="save">Speichern</button>
    <button value="add" class="primary">Speichern und Sensor hinzufügen</button></div>
    </form>`)
  modal.querySelector('form').onsubmit = event => {
    event.preventDefault()
    const fields = new FormData(event.target)
    device = { name: fields.get('name').trim(), address: fields.get('address').trim(), group: fields.get('group').trim(), sensors: [] }
    devices.push(device)
    sensor = null
    get('search').value = ''
    collapsed.delete(device.group)
    modal.close()
    document.body.classList.remove('menu')
    render()
    window.scrollTo(0, 0)
    if (event.submitter.value === 'add') showCatalog()
  }
}

function showCatalog() {
  showDialog('Sensor hinzufügen', `<p>${escapeHTML(device.name)} · Beispieldaten</p>
    <input type="search" id="filter" placeholder="Sensortyp suchen" aria-label="Sensortyp suchen"><div id="types"></div>`)
  const update = () => {
    const query = get('filter').value.trim().toLowerCase()
    const types = get('types')
    types.replaceChildren()
    const groups = new Map()
    for (const [type, definition] of Object.entries(catalog)) {
      const { group, name } = definition
      if (!`${group} ${name}`.toLowerCase().includes(query)) continue
      if (!groups.has(group)) {
        const heading = document.createElement('h3')
        heading.textContent = group
        const options = document.createElement('div')
        types.append(heading, options)
        groups.set(group, options)
      }
      const button = document.createElement('button')
      button.className = 'choice'
      button.textContent = name
      button.onclick = () => configure(type)
      groups.get(group).append(button)
    }
    if (!groups.size) types.textContent = 'Keine passenden Sensoren.'
  }
  get('filter').oninput = update
  update()
}

function configure(type) {
  const definition = catalog[type]
  const choices = definition.choices || []
  const fields = choices.map(value => {
    const exists = device.sensors.some(item => item.type === type && item.target === value)
    return `<label class="check"><input type="checkbox" name="target" value="${value}" ${exists ? 'disabled' : ''}>
      ${value} ${exists ? ' (vorhanden)' : ''}</label>`
  }).join('')
  showDialog(definition.group + ' · ' + definition.name, `<form>
    <p>${escapeHTML(device.name)} · Simulierte Messwerte</p>${fields}
    ${definition.field ? `<label>${definition.field}<input name="target" required pattern=".*\\S.*" maxlength="100" placeholder="${definition.example}"></label>` : ''}
    <label>Abfrageintervall<select name="interval">
      <option value="30">30 Sekunden</option><option value="60" selected>1 Minute</option>
      <option value="300">5 Minuten</option></select></label>
    <div class="actions"><button type="button" id="back">Zurück</button>
    <button id="save" class="primary">Sensor hinzufügen</button></div></form>`)
  get('back').onclick = showCatalog
  const form = modal.querySelector('form')
  if (choices.length) {
    form.onchange = () => {
      const count = form.querySelectorAll(':checked[type=checkbox]').length
      get('save').disabled = count === 0
      get('save').textContent = count > 1 ? `${count} Sensoren hinzufügen` : 'Sensor hinzufügen'
    }
    form.onchange()
  }
  form.onsubmit = event => {
    event.preventDefault()
    const data = new FormData(form)
    const targets = choices.length ? data.getAll('target') : [data.get('target') || '']
    const additions = targets.map(value => createSensor(type, value.trim(), Number(data.get('interval'))))
    if (!additions.length) return
    device.sensors.push(...additions)
    sensor = additions[0]
    hours = 24
    modal.close()
    render()
    window.scrollTo(0, 0)
  }
}

get('search').oninput = renderTree
get('addDevice').onclick = showDeviceForm
get('reset').onclick = () => {
  if (confirm('Alle Änderungen an der Demo verwerfen?')) location.reload()
}
get('openMenu').onclick = () => document.body.classList.add('menu')
get('closeMenu').onclick = () => document.body.classList.remove('menu')
render()
