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
  if (item.paused || item.scheduledOff) return 'paused'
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

function render(device, data) {
  activeChart = null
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
        'Abhängig von ' + parent.name + ' · ' + (sensor.kind ? sensorTitle(sensor) : 'Ping') + (sensor.paused || sensor.scheduledOff ? ' (pausiert)' : ''))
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
    get('detail').innerHTML = '<div class="empty"><h2>Noch keine Sensoren</h2>Wähle Ping, TCP, DNS, SNMP, SSH oder HTTPS aus.</div><div class="actions"><button id="removeDevice">Gerät löschen</button></div>'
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
    ${rangeButtons()}</div>
    <div class="legend">${fields.map(([name,value],index) =>
      `<div><span>${name}</span><strong>${format(value,index === 3 ? '%' : 'ms')}</strong></div>`).join('')}</div>
    <p id="problem"></p>
    <div class="ranges metrics">
      <button data-metric="avg" aria-pressed="${metric === 'avg'}">Antwortzeit</button>
      <button data-metric="loss" aria-pressed="${metric === 'loss'}">Paketverlust</button></div>
    ${graph(data,item.interval)}
    <div class="actions"><small>Letzte Messung · ${last}</small>
    <button id="edit">Bearbeiten</button><button id="now" ${item.paused || item.scheduledOff || item.busy ? 'disabled' : ''}>${item.busy ? 'Misst …' : 'Jetzt prüfen'}</button>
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
  scheduleButton(item)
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
    const [items,dashboard,system,networks] = await Promise.all([
      request(''),request('/dashboard','GET',undefined,'/api'),
      page === 'system' && account.admin ? request('/system','GET',undefined,'/api') : null,
      page === 'maps' ? templateAPI('/maps') : null
    ])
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
    const data = sensor ? await loadHistory(item,sensor) : null
    if (current !== generation) return
    if (networks && (mapPointer || mapSaving)) return
    if (networks) networkMaps = networks
    const signature = JSON.stringify([items,dashboard,networks,data?.now,location.hash,activeSensor,hours,metric,trafficView])
    systemData = system
    devices = items
    overview = dashboard
    favorites = new Set(dashboard.favorites.map(f => f.device ? 'd' + f.device : 's' + f.source))
    if (system || signature !== lastView || Date.now()-lastDraw >= 60000) {
      const focus = document.activeElement
      const time = focus?.id === 'historyPlot' ? activeChart?.times[activeChart.index] : null
      updateLayout(item,data)
      if (item && time != null && activeChart) inspectPoint(nearestTime(activeChart.times,time))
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
  let selectedTemplate
  const path = device ? '/' + device.id + (clone ? '/clone' : '') : ''
  dialog(clone ? 'Gerät klonen' : edit ? 'Gerät bearbeiten' : 'Gerät hinzufügen', `<label>Gerätename<input name="name" required maxlength="64" placeholder="Webserver 01"></label>
    <label>IP-Adresse oder DNS-Name<input name="address" required maxlength="253" placeholder="127.0.0.1"></label>
    <label>Gruppe<input name="group" list="groups" required maxlength="48" value="Server"></label>
    <small>Untergruppen mit / trennen, z. B. Büro/Server. Zugänge und Regeln gelten für die genaue Gruppe.</small>
    <datalist id="groups"></datalist><small id="groupInfo"></small>
    ${device ? '' : '<label>Gerätevorlage<select id="templateChoice"><option value="0">Ohne Vorlage</option></select></label><div id="templateSummary"></div>'}
    <label>Abhängig von<select name="dependency" id="dependency"><option value="0">Keinem Sensor</option></select></label>
    <small>Fällt dieser Sensor aus, laufen die Messungen weiter. Folgealarme werden unterdrückt.</small>
    ${clone && sensorList(device).length ? `<div class="batchHeader"><label class="check"><input type="checkbox" id="cloneAll">Alle Sensoren</label>
      <small id="cloneCount"></small></div><div class="batchScroll" id="cloneSensors"></div>
      <label class="check"><input type="checkbox" id="cloneSchedules" checked>Zeitpläne übernehmen</label>` : ''}
    ${clone ? '<p>Die kopierten Sensoren starten pausiert. Die Kopie erbt die Zugänge und Alarmregeln der Zielgruppe. Eigene Zugänge, SSH-Hostschlüssel und Messwerte werden nicht kopiert.</p>' : ''}
    ${edit ? '<small>Zum Verschieben einfach die Gruppe ändern. Leere Gruppen werden mit ihren Zugängen, Regeln und Wartungsfenstern entfernt.</small>' : ''}
    <div class="actions"><button value="save" class="primary">${clone ? 'Klonen' : 'Speichern'}</button>
    ${device ? '' : '<button value="add">Speichern und Sensor hinzufügen</button>'}</div>`,
    (fields, next) => {
      const body = Object.fromEntries(fields)
      const template = selectedTemplate?.()
      body.dependency = Number(body.dependency)
      if (clone && get('cloneSensors')) {
        body.sources = Array.from(get('cloneSensors').querySelectorAll('input:checked'),box => Number(box.value))
        body.withoutSchedules = !get('cloneSchedules').checked
      }
      if (edit && body.address.trim() !== device.address &&
          !confirm('Adresse ändern? Eigene SNMP- und SSH-Zugänge sowie Hostschlüssel werden entfernt. Alle Sensoren außer Ping werden pausiert. Die Historie bleibt erhalten.')) return
      if (edit && body.group.trim() !== device.group && devices.filter(item => item.group === device.group).length === 1 &&
          !confirm('Das letzte Gerät verlässt die Gruppe. Ihre Zugänge, Alarmregeln und Wartungsfenster werden gelöscht. Fortfahren?')) return
      action(path, edit ? 'PUT' : 'POST', body, ({ id, port, groupVersion, sshPort }) => {
        get('search').value = ''
        const parts = body.group.trim().split('/')
        for (let i=1;i<=parts.length;i++) collapsed.delete(parts.slice(0,i).join('/'))
        history.pushState(null,'','#' + id)
        readRoute()
        document.body.classList.remove('menu')
        activeSensor = null
        const created = { ...body, id, address:body.address.trim(), group: body.group.trim(), port, groupPort: port, groupVersion, snmpVersion:groupVersion, sshPort, sshGroupPort:sshPort, sensors: [] }
        if (!devices.some(item => item.id === id)) devices.push(created)
        if (template) runTemplate([created],template)
        else if (next === 'add') sensorPicker(created)
      })
    })
  if (clone && get('cloneSensors')) cloneChoices(device)
  if (!device) {
    const menu = get('templateChoice')
    templateAPI('/templates').then(templates => {
      if (!menu.isConnected) return
      selectedTemplate = templateMenu(templates,0,template => {
        modal.querySelector('[value=add]').hidden = !!template
      })
    }).catch(error => {
      if (menu.isConnected) message(error,get('formError'))
    })
  }
  for (const parent of devices) {
    if (edit && parent.id === device.id) continue
    for (const sensor of sensorList(parent)) {
      const title = sensor.kind ? sensorTitle(sensor) : 'Ping'
      const label = parent.group + ' / ' + parent.name + ' · ' + title + (sensor.paused || sensor.scheduledOff ? ' (pausiert)' : '')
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
get('importCSV').onclick = importDevices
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
  if (account?.admin && !document.hidden && !get('inventoryTools').hidden) updateDiscoveryCount()
  setTimeout(poll, 4000)
}
for (const el of document.querySelectorAll('[data-icon]')) el.prepend(icon(el.dataset.icon))
setupHistory()
startSession()
