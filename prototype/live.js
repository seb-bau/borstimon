const get = id => document.getElementById(id)
const modal = get('modal')
const states = {
  ok: 'OK', warn: 'Warnung', failed: 'Fehler', paused: 'Pausiert',
  blocked: 'Folgealarme unterdrückt', pending: 'Warte auf Messung', emptyDevice: 'Kein Sensor', stale: 'Veraltet'
}
const collapsed = new Set()
let devices = []
let selected = Number(location.hash.slice(1))
let hours = 1
let metric = 'avg'
let generation = 0
let loading = false

function state(item) {
  if (!item.interval) return 'emptyDevice'
  if (item.paused) return 'paused'
  if (!item.at) return 'pending'
  if (item.stale) return 'stale'
  if (item.alarm === 2 || item.problem || item.status === 2 || (item.kind === 'ssh_service' && item.status !== 1)) return 'failed'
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

function choose(id) {
  selected = id
  activeSensor = null
  location.hash = String(id)
  document.body.classList.remove('menu')
  metric = 'avg'
  refresh()
}

function renderTree() {
  const tree = get('tree')
  const query = get('search').value.toLowerCase().trim()
  tree.replaceChildren()
  const groups = new Map()
  for (const item of devices) {
    if (!`${item.address} ${item.name} ${item.group}`.toLowerCase().includes(query)) continue
    if (!groups.has(item.group)) groups.set(item.group, [])
    groups.get(item.group).push(item)
  }
  for (const [group, items] of groups) {
    const open = !collapsed.has(group)
    const heading = document.createElement('button')
    heading.className = 'group'
    heading.textContent = `${open ? '⌄' : '›'}  ${group}  (${items.length})`
    heading.setAttribute('aria-expanded', open)
    heading.onclick = () => {
      if (open) collapsed.add(group)
      else collapsed.delete(group)
      renderTree()
    }
    const bar = document.createElement('div')
    bar.className = 'groupBar'
    const settings = textElement('button', 'SNMP')
    settings.title = 'SNMP-Zugang · ' + group
    settings.setAttribute('aria-label', settings.title)
    settings.setAttribute('data-configured', Boolean(items[0].groupPort))
    settings.onclick = () => groupCredentials(group)
    bar.append(heading, settings, sshGroupButton(group,items[0].sshGroupPort))
    const alarms = alertButton('Alarme',() => openAlerts('rules','g:' + group))
    alarms.title = 'Alarmregeln · ' + group
    alarms.setAttribute('aria-label',alarms.title)
    alarms.className = 'groupAlarms'
    bar.append(alarms)
    tree.append(bar)
    if (!open) continue
    for (const item of items) {
      const button = document.createElement('button')
      const dot = document.createElement('i')
      const summary = item.blocker ? 'blocked' : deviceState(item)
      dot.className = 'dot ' + summary
      button.title = item.address + ' · ' + states[summary]
      button.setAttribute('aria-current', item.id === selected)
      button.append(dot, item.name)
      button.onclick = () => choose(item.id)
      tree.append(button)
    }
  }
  if (!groups.size) tree.textContent = devices.length ? 'Keine Treffer' : 'Keine Geräte'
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
    const color = key === 'outgoing' ? '#7453ce' : '#007a70'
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
      paths.push(`<circle cx="${x}" cy="${y}" r="3" fill="${color}"><title>${title}</title></circle>`)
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
      <path d="M0 0H900 M0 86H900 M0 172H900" stroke="#dce4ef" stroke-dasharray="4 4"/>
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
  if (!device) {
    title.textContent = account.admin ? 'Erstes Gerät anlegen' : 'Noch keine Geräte'
    get('device').querySelector('span').textContent = account.admin ? 'Für einen lokalen Test kannst du 127.0.0.1 verwenden.' : ''
    configure.textContent = '＋ Gerät hinzufügen'
    configure.onclick = addDevice
    return
  }
  title.textContent = device.name
  get('device').querySelector('span').textContent = device.address
  configure.textContent = '＋ Sensor hinzufügen'
  configure.onclick = () => sensorPicker(device)
  renderSensors(device, item)
  get('device').querySelector('.tools').insertBefore(alertButton('Alarmregeln',() => openAlerts('rules','d:' + device.id)),configure)
  const tools = get('device').querySelector('.tools')
  tools.prepend(alertButton('Gerät bearbeiten',() => deviceDialog(device)),alertButton('Klonen',() => deviceDialog(device,true)))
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

async function refresh() {
  const current = ++generation
  loading = true
  try {
    const items = await request('')
    const item = items.find(row => row.id === selected) || items[0]
    const sensor = selectedSensor(item)
    const suffix = sensor?.kind ? '&sensor=' + sensor.id : ''
    const data = sensor ? await request(`/${item.id}/history?hours=${hours}${suffix}`) : null
    if (current !== generation) return
    devices = items
    const count = items.filter(item => !item.blocker).flatMap(sensorList).filter(item => item.alarm && !item.paused).length
    get('openAlerts').textContent = count ? 'Alarme · ' + count : 'Alarme'
    get('openAlerts').classList.toggle('hasAlerts',count > 0)
    selected = item?.id
    const focus = document.activeElement
    renderTree()
    render(item, data)
    if (focus?.id && !focus.isConnected) get(focus.id)?.focus({ preventScroll: true })
    if (get('connection').textContent.startsWith('Verbindung unterbrochen')) message(null)
    get('connection').textContent = 'Verbunden · ' + new Date().toLocaleTimeString('de-DE')
  } catch (error) {
    if (current !== generation) return
    get('connection').textContent = 'Verbindung unterbrochen · Anzeige veraltet'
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
        collapsed.delete(body.group.trim())
        selected = id
        location.hash = String(id)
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
  selected = Number(location.hash.slice(1))
  refresh()
}
async function poll() {
  if (!loading) await refresh()
  setTimeout(poll, 4000)
}
startSession()
