const get = id => document.getElementById(id)
const modal = get('modal')
const states = {
  ok: 'OK', warn: 'Warnung', failed: 'Fehler', paused: 'Pausiert',
  blocked: 'Folgealarme unterdrückt', pending: 'Warte auf Messung', emptyDevice: 'Kein Sensor', stale: 'Veraltet'
}
const collapsed = new Set()
let devices = []
let selected
let hours = 1
let metric = 'avg'
let generation = 0
let loading = false

function state(item) {
  if (!item.interval) return 'emptyDevice'
  if (item.paused) return 'paused'
  if (!item.at) return 'pending'
  if (item.stale) return 'stale'
  if (item.alarm === 2 || item.loss === 100 || item.problem || item.status === 2 || (item.kind === 'ssh_service' && item.status !== 1)) return 'failed'
  if (item.kind && item.incoming == null) return 'pending'
  return item.alarm === 1 || item.loss || item.webResult?.warning ? 'warn' : 'ok'
}

function format(value, unit) {
  return value == null ? '—' : value.toLocaleString('de-DE', { maximumFractionDigits: 3 }) + ' ' + unit
}

async function request(path, method = 'GET', body, base = '/api/devices') {
  const response = await fetch(base + path, {
    method, signal: AbortSignal.timeout(15000),
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body)
  })
  if (response.status === 401 && account) location.reload()
  if (!response.ok) throw Object.assign(new Error(await response.text()), {status: response.status})
  if (response.status !== 204) return response.json()
}

function message(error, target = get('error')) {
  target.hidden = !error
  target.textContent = !error ? '' : error instanceof TypeError || error.name === 'TimeoutError' ? 'Der Monitoring-Server ist nicht erreichbar.' : error.message
}

function graph(data, interval, kind, customUnit) {
  const end = Date.parse(data.now)
  const span = hours * 3600000
  const gap = Math.max(interval * 2.2, {1: 10, 24: 600, 168: 3600}[hours]) * 1000
  const keys = kind === 'traffic' ? ['incoming','outgoing'] : [kind ? 'incoming' : metric]
  const trafficPeak = Math.max(0, ...data.points.map(point => Math.max(point.incoming || 0,point.outgoing || 0)))
  const scale = trafficPeak >= 1e9 ? 3 : trafficPeak >= 1e6 ? 2 : trafficPeak >= 1000 ? 1 : 0
  const unit = customUnit || (kind === 'traffic' ? ['bit/s','kbit/s','Mbit/s','Gbit/s'][scale] : kind ? '' : metric === 'avg' ? 'ms' : '%')
  const divisor = kind === 'traffic' && !customUnit ? 1000 ** scale : 1
  const peak = Math.max(.001, ...data.points.flatMap(point => keys.map(key => Math.abs(point[key] || 0) / divisor)))
  const maximum = unit === '%' ? 100 : peak * 1.1
  const minimum = data.points.some(point => keys.some(key => point[key] < 0)) ? -maximum : 0
  const paths = []
  for (const key of keys) {
    const color = key === 'outgoing' ? 'var(--secondary)' : 'var(--accent)'
    let previous
    for (const point of data.points) {
      if (point[key] == null) {
        previous = null
        continue
      }
      const value = point[key] / divisor
      const time = Date.parse(point.at)
      const x = (1 - (end - time) / span) * 900
      const y = 172 * (maximum - value) / (maximum - minimum)
      if (previous && time - previous.time <= gap) {
        paths.push(`<path d="M${previous.x} ${previous.y}L${x} ${y}" stroke="${color}" stroke-width="2" vector-effect="non-scaling-stroke"/>`)
      }
      const title = new Date(time).toLocaleString('de-DE') + ' · ' + (kind === 'traffic' ? (key === 'incoming' ? 'Empfang ' : 'Versand ') + (customUnit ? format(value,unit) : bandwidth(point[key])) : format(value, unit))
      paths.push(`<circle cx="${x}" cy="${y}" r="2.3" fill="${color}"><title>${title}</title></circle>`)
      previous = { x, y, time }
    }
  }
  if (!paths.length) return '<div class="empty">Noch keine Messwerte für diesen Zeitraum.</div>'
  const times = [1, .75, .5, .25, 0].map(part => {
    const date = new Date(end - part * span)
    const options = hours === 168 ? { day: '2-digit', month: '2-digit' } : { hour: '2-digit', minute: '2-digit' }
    return '<span>' + date.toLocaleString('de-DE', options) + '</span>'
  })
  return `<div class="chart">
    <div class="scale"><span>${format(maximum, unit)}</span><span>${format((maximum + minimum) / 2, unit)}</span><span>${format(minimum, unit)}</span></div>
    <svg viewBox="0 0 900 172" preserveAspectRatio="none" aria-label="Messverlauf">
      <path d="M0 0H900 M0 86H900 M0 172H900" stroke="var(--line)" stroke-dasharray="4 4"/>
      ${paths.join('')}
    </svg>
    <div class="time">${times.join('')}</div></div>`
}

function render(device, data) {
  const item = selectedSensor(device)
  get('list').hidden = true
  get('path').textContent = device ? 'Geräte / ' + device.group : 'Geräte'
  get('detail').hidden = !device
  get('device').innerHTML = '<div><h1></h1><span></span></div><button class="primary" id="configure"></button>'
  const title = get('device').querySelector('h1')
  const configure = get('configure')
  title.textContent = device.name
  title.append(star(device))
  get('device').querySelector('span').textContent = device.address
  configure.textContent = 'Sensor hinzufügen'
  configure.prepend(icon('plus'))
  configure.onclick = () => sensorPicker(device)
  const tools = node('div','tools')
  tools.append(keyButton('more','Gerät verwalten',() => deviceActions(device)),configure)
  get('device').append(tools)
  drawSensorList(device)
  if (device.dependency) {
    const parent = devices.find(item => sensorList(item).some(sensor => sourceId(sensor) === device.dependency))
    const sensor = sensorList(parent).find(item => sourceId(item) === device.dependency)
    const blocker = devices.find(item => item.id === device.blocker)
    if (parent) {
      const note = textElement('small',blocker ? 'Folgealarme unterdrückt · Ausfall von ' + blocker.name :
        'Abhängig von ' + parent.name + ' · ' + (sensor.kind ? sensorTitle(sensor) : 'Ping') + (sensor.paused ? ' (pausiert)' : ''))
      note.className = 'dependencyNote'
      title.parentElement.append(note)
    }
  }
  if (device.maintenance) {
    const maintenance = alertButton('Wartung aktiv',() => openAlerts('windows','d:' + device.id))
    maintenance.className = 'maintenance'
    maintenance.disabled = !account.admin
    title.after(maintenance)
  }
  if (!item) {
    get('detail').innerHTML = '<div class="empty"><h2>Noch keine Sensoren</h2>Wähle Ping, SNMP, SSH oder HTTPS aus.</div><div class="actions"><button id="removeDevice">Gerät löschen</button></div>'
    get('removeDevice').onclick = () => {
      if (confirm('Gerät löschen?')) action('/' + device.id, 'DELETE')
    }
    return
  }
  if (item.kind) {
    renderSensor(device, item, data)
    return
  }
  const status = state(item)
  const last = item.at ? new Date(item.at).toLocaleString('de-DE') : 'ausstehend'
  const fields = [['Mittelwert', item.avg], ['Minimum', item.min], ['Maximum', item.max], ['Paketverlust', item.loss]]
  get('detail').innerHTML = `<div class="row"><div><small>ICMP · alle ${item.interval} s</small>
    <h2>Ping <span class="badge ${status}">${status === 'warn' && item.loss ? 'Paketverlust' : states[status]}</span></h2></div>
    <div class="ranges">${[1,24,168].map(value =>
      `<button data-hours="${value}" aria-pressed="${hours === value}">${value === 168 ? '7 Tage' : value + ' Std.'}</button>`).join('')}</div></div>
    <div class="legend">${fields.map(([name,value],index) =>
      `<div><span>${name}</span><strong>${format(value,index === 3 ? '%' : 'ms')}</strong></div>`).join('')}</div>
    <p id="problem"></p>
    <div class="ranges metrics">
      <button data-metric="avg" aria-pressed="${metric === 'avg'}">Antwortzeit</button>
      <button data-metric="loss" aria-pressed="${metric === 'loss'}">Paketverlust</button></div>
    ${graph(data,item.interval)}
    <div class="actions"><small>Letzte Messung · ${last}</small>
    <button id="edit">Bearbeiten</button><button id="now" ${item.paused || item.busy ? 'disabled' : ''}>${item.busy ? 'Misst …' : 'Jetzt prüfen'}</button>
    <button id="pause">${item.paused ? 'Fortsetzen' : 'Pausieren'}</button>
    <button id="remove">Sensor löschen</button></div>`
  get('problem').textContent = item.problem || ''
  document.querySelectorAll('[data-hours]').forEach(button => {
    button.onclick = () => {
      hours = Number(button.dataset.hours)
      refresh()
    }
  })
  document.querySelectorAll('[data-metric]').forEach(button => {
    button.onclick = () => {
      metric = button.dataset.metric
      render(device, data)
      paintTrends()
    }
  })
  get('edit').onclick = () => pingDialog(item)
  get('now').onclick = () => {
    get('now').disabled = true
    action('/' + item.id + '/check', 'POST')
  }
  get('pause').onclick = () => action('/' + item.id + '/ping', 'PUT', {interval:item.interval, paused:!item.paused})
  get('remove').onclick = () => {
    if (confirm('Ping-Sensor und alle zugehörigen Messwerte unwiderruflich löschen?')) action('/' + item.id + '/ping', 'DELETE')
  }
}

let lastView
let lastDraw = 0

async function refresh() {
  const current = ++generation
  loading = true
  try {
    const [items,dashboard] = await Promise.all([request(''),request('/dashboard','GET',undefined,'/api')])
    if (current !== generation) return
    const item = items.find(row => row.id === selected)
    if (page === 'device' && !item) {
      history.replaceState(null,'','#dashboard')
      readRoute()
    }
    const sensor = selectedSensor(item)
    if (item && activeSensor && (!sensor || (sensor.kind ? sensor.id : 'ping') !== activeSensor)) {
      activeSensor = null
      history.replaceState(null,'','#' + item.id)
    }
    const suffix = sensor?.kind ? '&sensor=' + sensor.id : ''
    const data = sensor ? await request(`/${item.id}/history?hours=${hours}${suffix}`) : null
    if (current !== generation) return
    const signature = JSON.stringify([items,dashboard,data?.points,location.hash,activeSensor,hours,metric,trafficView])
    devices = items
    overview = dashboard
    favorites = new Set(dashboard.favorites.map(f => f.device ? 'd' + f.device : 's' + f.source))
    if (signature !== lastView || Date.now()-lastDraw >= 60000) {
      const focus = document.activeElement
      updateLayout(item,data)
      if (focus?.id && !focus.isConnected) get(focus.id)?.focus({ preventScroll: true })
      lastView = signature
      lastDraw = Date.now()
    }
    if (get('connection').classList.contains('lost')) message(null)
    get('connection').className = 'online'
    get('connection').textContent = 'Live · ' + new Date().toLocaleTimeString('de-DE')
  } catch (error) {
    if (current !== generation) return
    get('connection').className = 'lost'
    get('connection').textContent = 'Verbindung unterbrochen'
    message(error)
  } finally {
    if (current === generation) loading = false
  }
}

async function action(path, method, body, after) {
  const form = modal.open ? modal.querySelector('form') : null
  if (form) form.querySelectorAll('button').forEach(button => button.disabled = true)
  try {
    const result = await request(path, method, body)
    message(null)
    if (form && form.isConnected && modal.open) modal.close()
    if (after) after(result)
    if (page === 'device') history.replaceState(null,'','#' + selected + (activeSensor ? '/' + activeSensor : ''))
  } catch (error) {
    message(error, form?.isConnected && modal.open ? get('formError') : get('error'))
    if (form) form.querySelectorAll('button').forEach(button => button.disabled = false)
  }
  await refresh()
}

function dialog(title, fields, submit) {
  modal.innerHTML = `<div class="row"><h2 id="modalTitle"></h2>
    <button id="close" aria-label="Schließen">×</button></div><form>${fields}<p id="formError" role="alert" hidden></p></form>`
  get('modalTitle').textContent = title
  get('close').onclick = () => modal.close()
  modal.querySelector('form').onsubmit = event => {
    event.preventDefault()
    submit(new FormData(event.target), event.submitter?.value)
  }
  modal.classList.remove('wide')
  if (!modal.open) modal.showModal()
  modal.querySelector('input,select,form button')?.focus()
}

function addDevice() {
  deviceDialog()
}

function sourceId(sensor) {
  return sensor.kind ? sensor.id : -sensor.pingId
}

function deviceDialog(device,clone = false) {
  const edit = device && !clone
  const path = device ? '/' + device.id + (clone ? '/clone' : '') : ''
  dialog(clone ? 'Gerät klonen' : edit ? 'Gerät bearbeiten' : 'Gerät hinzufügen', `<label>Gerätename<input name="name" required maxlength="64" placeholder="Webserver 01"></label>
    <label>IP-Adresse oder DNS-Name<input name="address" required maxlength="253" placeholder="127.0.0.1"></label>
    <label>Gruppe<input name="group" list="groups" required maxlength="48" value="Server"></label>
    <small>Untergruppen mit / trennen, z. B. Büro/Server. Zugänge und Regeln gelten für die genaue Gruppe.</small>
    <datalist id="groups"></datalist><small id="groupInfo"></small>
    <label>Abhängig von<select name="dependency" id="dependency"><option value="0">Keinem Sensor</option></select></label>
    <small>Fällt dieser Sensor aus, laufen die Messungen weiter. Folgealarme werden unterdrückt.</small>
    ${clone ? '<p>Alle Sensoren starten pausiert. Die Kopie erbt die Zugänge und Alarmregeln der Zielgruppe. Eigene Zugänge, SSH-Hostschlüssel und Messwerte werden nicht kopiert.</p>' : ''}
    ${edit ? '<small>Zum Verschieben einfach die Gruppe ändern. Leere Gruppen werden mit ihren Zugängen, Regeln und Wartungsfenstern entfernt.</small>' : ''}
    <div class="actions"><button value="save" class="primary">${clone ? 'Klonen' : 'Speichern'}</button>
    ${device ? '' : '<button value="add">Speichern und Sensor hinzufügen</button>'}</div>`,
    (fields, next) => {
      const body = Object.fromEntries(fields)
      body.dependency = Number(body.dependency)
      if (edit && body.address.trim() !== device.address &&
          !confirm('Adresse ändern? Eigene SNMP- und SSH-Zugänge sowie Hostschlüssel werden entfernt. Alle Sensoren außer Ping werden pausiert. Die Historie bleibt erhalten.')) return
      if (edit && body.group.trim() !== device.group && devices.filter(item => item.group === device.group).length === 1 &&
          !confirm('Das letzte Gerät verlässt die Gruppe. Ihre Zugänge, Alarmregeln und Wartungsfenster werden gelöscht. Fortfahren?')) return
      action(path, edit ? 'PUT' : 'POST', body, ({ id, port, sshPort }) => {
        get('search').value = ''
        const parts = body.group.trim().split('/')
        for (let i=1;i<=parts.length;i++) collapsed.delete(parts.slice(0,i).join('/'))
        history.pushState(null,'','#' + id)
        readRoute()
        document.body.classList.remove('menu')
        activeSensor = null
        const created = { ...body, id, group: body.group.trim(), port, groupPort: port, sshPort, sshGroupPort:sshPort, sensors: [] }
        if (!devices.some(item => item.id === id)) devices.push(created)
        if (next === 'add') sensorPicker(created)
      })
    })
  for (const parent of devices) {
    if (edit && parent.id === device.id) continue
    for (const sensor of sensorList(parent)) {
      const title = sensor.kind ? sensorTitle(sensor) : 'Ping'
      const label = parent.group + ' / ' + parent.name + ' · ' + title + (sensor.paused ? ' (pausiert)' : '')
      get('dependency').append(new Option(label,sourceId(sensor)))
    }
  }
  get('dependency').value = String(device?.dependency || 0)
  for (const group of new Set(devices.map(item => item.group))) get('groups').append(new Option(group))
  const input = modal.querySelector('[name=group]')
  if (device) {
    input.value = device.group
    modal.querySelector('[name=name]').value = clone ? (device.name.slice(0,56) + ' · Kopie') : device.name
    modal.querySelector('[name=address]').value = clone ? '' : device.address
  }
  input.oninput = () => {
    const member = devices.find(item => item.group === input.value.trim())
    const protocols = [member?.groupPort && 'SNMP',member?.sshGroupPort && 'SSH'].filter(Boolean)
    get('groupInfo').textContent = protocols.length ? 'Von der Gruppe übernommen · ' + protocols.join(' und ') : ''
  }
  input.oninput()
}

function pingDialog(item) {
  dialog(item.name + ' · ' + (item.interval ? 'Sensor bearbeiten' : 'Sensor hinzufügen'),
    `<label>Sensortyp<select><option>Ping (ICMP)</option></select></label>
    <label>Abfrageintervall<select name="interval" id="interval">
      <option value="30">30 Sekunden</option><option value="60">1 Minute</option>
      <option value="300">5 Minuten</option></select></label>
    <p>Jede Messung erfasst Antwortzeit und Paketverlust aus drei Paketen.</p>
    <div class="actions"><button class="primary">${item.interval ? 'Speichern' : 'Ping hinzufügen'}</button></div>`,
    fields => action('/' + item.id + '/ping', 'PUT', {interval:Number(fields.get('interval')), paused:!!item.paused}, () => { activeSensor = 'ping' }))
  get('interval').value = item.interval || 60
}

modal.addEventListener('close', () => {
  if (!modal.open) modal.replaceChildren()
})
get('search').oninput = () => { collapsed.clear(); renderTree() }
get('addDevice').onclick = addDevice
get('openAlerts').onclick = () => openAlerts()
get('openMenu').onclick = () => document.body.classList.add('menu')
get('closeMenu').onclick = () => document.body.classList.remove('menu')
window.onhashchange = () => {
  if (!account) return
  readRoute()
  lastView = null
  refresh()
}
async function poll() {
  if (!loading) await refresh()
  setTimeout(poll, 4000)
}
for (const el of document.querySelectorAll('[data-icon]')) el.prepend(icon(el.dataset.icon))
startSession()
