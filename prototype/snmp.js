let activeSensor = null
let trafficView = 'rate'
const intervalSelect = `<label>Abfrageintervall<select name="interval" id="interval">
  <option value="30">30 Sekunden</option><option value="60" selected>1 Minute</option>
  <option value="300">5 Minuten</option></select></label>`

function textElement(tag, value) {
  const node = document.createElement(tag)
  node.textContent = value
  return node
}

function bandwidth(value) {
  if (value == null) return '—'
  const scale = value >= 1e9 ? 3 : value >= 1e6 ? 2 : value >= 1000 ? 1 : 0
  return format(value / 1000 ** scale, ['bit/s','kbit/s','Mbit/s','Gbit/s'][scale])
}

function sensorList(device) {
  if (!device) return []
  return device.interval ? [device, ...device.sensors] : device.sensors
}

function deviceState(device) {
  const statuses = sensorList(device).map(state)
  return ['failed','warn','stale','pending','ok','paused'].find(value => statuses.includes(value)) || 'emptyDevice'
}

function selectedSensor(device) {
  const items = sensorList(device)
  return items.find(item => (item.kind ? item.id : 'ping') === activeSensor) || items[0]
}

function sensorTitle(item) {
  if (!item.kind) return 'Ping'
  return (item.kind === 'traffic' ? 'Traffic · ' : 'OID · ') + item.label
}

function renderSensors(device, selectedItem) {
  const tools = document.createElement('div')
  tools.className = 'tools'
  const access = textElement('button', device.port ? 'SNMP-Zugang' : 'SNMP einrichten')
  access.onclick = () => credentials(device)
  const browse = textElement('button', 'SNMP-Browser')
  browse.onclick = () => withAccess(device, browserDialog)
  tools.append(access, browse, get('configure'))
  get('device').append(tools)
  const items = sensorList(device)
  const list = get('list')
  list.hidden = !items.length
  list.replaceChildren(textElement('h2', `Sensoren (${items.length})`))
  for (const item of items) {
    const row = document.createElement('button')
    const status = state(item)
    row.className = 'sensor live-row'
    row.setAttribute('aria-pressed', item === selectedItem)
    const label = textElement('span', sensorTitle(item))
    label.append(textElement('small', item.kind ? 'SNMPv2c · ' + (item.kind === 'traffic' ? 'Port ' : '') + item.target : 'ICMP'))
    const badge = textElement('span', states[status])
    badge.className = 'badge ' + status
    const value = item.kind === 'traffic' ? '↓ ' + bandwidth(item.incoming) + '  ↑ ' + bandwidth(item.outgoing)
      : item.kind ? format(item.incoming,'') : format(item.avg,'ms')
    row.append(label, badge, textElement('span', value), textElement('span', item.interval + ' s'))
    row.onclick = () => {
      activeSensor = item.kind ? item.id : 'ping'
      trafficView = 'rate'
      metric = 'avg'
      refresh()
      get('device').scrollIntoView()
    }
    list.append(row)
  }
}

function sensorPicker(device) {
  dialog('Sensor hinzufügen', `<div class="picker">
    <button type="button" id="pickPing">Ping · ICMP</button>
    <button type="button" id="pickPorts">SNMPv2c · Schnittstellen und Traffic</button>
    <button type="button" id="pickOID">SNMPv2c · OID im Browser auswählen</button>
    </div>`, () => {})
  if (device.interval) {
    get('pickPing').disabled = true
    get('pickPing').textContent += ' (vorhanden)'
  }
  get('pickPing').onclick = () => pingDialog(device)
  get('pickPorts').onclick = () => withAccess(device, portDialog)
  get('pickOID').onclick = () => withAccess(device, browserDialog)
}

function withAccess(device, next) {
  if (device.port) next(device)
  else credentials(device, next)
}

function credentials(device, next) {
  dialog('SNMPv2c · ' + device.name, `
    <label>UDP-Port<input type="number" name="port" min="1" max="65535" required value="${device.port || 161}"></label>
    <label>Lese-Community<input type="password" name="community" required maxlength="255" autocomplete="off"></label>
    <p>SNMPv2c überträgt die Community im Klartext. Verwende einen eigenen Lesezugang im Verwaltungsnetz.</p>
    <div class="actions"><button class="primary">Prüfen und speichern</button></div>`, fields => {
    const port = Number(fields.get('port'))
    action('/' + device.id + '/snmp', 'PUT', {port, community:fields.get('community')}, () => {
      if (next) next({...device, port})
    })
  })
}

function createSensors(device, kind, targets, fields) {
  const body = { kind, targets, label: fields.get('label') || '', interval: Number(fields.get('interval')) }
  action('/' + device.id + '/sensors', 'POST', body, ids => {
    trafficView = 'rate'
    activeSensor = ids[0]
    hours = 1
  })
}

async function portDialog(device) {
  dialog('Schnittstellen · ' + device.name, `
    <input id="portSearch" type="search" placeholder="Port oder Beschreibung filtern" aria-label="Ports filtern">
    <div class="tools"><button type="button" id="up">Aktive auswählen</button>
      <button type="button" id="all">Alle auswählen</button><button type="button" id="none">Auswahl aufheben</button></div>
    <div id="ports" class="results">Schnittstellen werden abgefragt …</div>
    ${intervalSelect}
    <div class="actions"><button class="primary" id="savePorts" disabled>Ports wählen</button></div>`,
    fields => createSensors(device,'traffic',fields.getAll('target'),fields))
  modal.classList.add('wide')
  const box = get('ports')
  try {
    const ports = await request('/' + device.id + '/snmp/ports')
    if (!box.isConnected || !modal.open) return
    box.textContent = ports.length ? '' : 'Keine lesbaren Schnittstellen gefunden. IF-MIB-Freigabe prüfen.'
    const used = new Set(device.sensors.filter(item => item.kind === 'traffic').map(item => item.target))
    const checks = []
    const update = () => {
      const count = checks.filter(check => check.checked).length
      get('savePorts').textContent = count > 256 ? 'Maximal 256 pro Auswahl' : count === 1 ? '1 Sensor hinzufügen' : count + ' Sensoren hinzufügen'
      get('savePorts').disabled = !count || count > 256
    }
    for (const port of ports) {
      const row = document.createElement('label')
      row.className = 'port'
      const check = document.createElement('input')
      check.type = 'checkbox'
      check.name = 'target'
      check.value = port.Index
      check.disabled = used.has(port.Index)
      check.onchange = update
      check.dataset.up = String(port.Status === 1)
      const title = textElement('span', port.Index + ' · ' + port.Name)
      if (port.Alias) title.append(textElement('small', port.Alias))
      const status = port.Status === 1 ? 'Aktiv' : port.Status === 2 ? 'Inaktiv' : 'Unbekannt'
      row.append(check, title, textElement('span', bandwidth(port.Speed || null)), textElement('span', check.disabled ? 'Vorhanden' : status))
      checks.push(check)
      box.append(row)
    }
    get('portSearch').oninput = event => {
      for (const row of box.children) row.hidden = !row.textContent.toLowerCase().includes(event.target.value.toLowerCase())
    }
    for (const id of ['up','all','none']) get(id).onclick = () => {
      for (const check of checks) {
        if (!check.disabled && (!check.parentNode.hidden || id === 'none')) {
          check.checked = id === 'all' || (id === 'up' && check.dataset.up === 'true')
        }
      }
      update()
    }
  } catch (error) {
    if (box.isConnected) box.textContent = error.message
  }
}

function browserDialog(device) {
  dialog('SNMP-Browser · ' + device.name, `
    <label>Numerische OID<input id="oid" required maxlength="512" value="1.3.6.1.2.1.1" list="roots"></label>
    <datalist id="roots"><option value="1.3.6.1.2.1.1">System</option><option value="1.3.6.1.2.1.2">Schnittstellen</option>
    <option value="1.3.6.1.2.1.31">Erweiterte Schnittstellen</option><option value="1.3.6.1.4.1">Hersteller</option></datalist>
    <div class="tools"><button class="primary">Teilbaum lesen</button><button type="button" id="exact">Einzelwert lesen</button>
    <input type="search" id="filter" aria-label="Geladene OIDs filtern" placeholder="Geladene Werte filtern"></div>
    <div class="results" id="oids"></div><button id="more" type="button" hidden>Weitere Werte laden</button>`, () => load(false))
  modal.classList.add('wide')
  const box = get('oids')
  const input = get('oid')
  let revision = 0
  function filter() {
    const query = get('filter').value.toLowerCase()
    for (const row of box.children) row.hidden = !row.textContent.toLowerCase().includes(query)
  }
  async function load(exact, cursor = '') {
    const current = ++revision
    const root = input.value.trim()
    const params = new URLSearchParams({root,cursor,exact:exact ? '1' : '0'})
    get('more').hidden = true
    if (!cursor) box.textContent = 'Werte werden abgefragt …'
    message(null,get('formError'))
    try {
      const data = await request(`/${device.id}/snmp/browse?${params}`)
      if (!box.isConnected || current !== revision) return
      if (!cursor) box.textContent = ''
      if (!data.rows.length && !cursor) box.textContent = 'Keine lesbaren Werte gefunden.'
      for (const entry of data.rows) {
        const row = document.createElement('div')
        row.className = 'oid'
        const name = textElement('strong',entry.Name || entry.Type)
        name.append(textElement('small',entry.OID))
        const value = textElement('span',entry.Value)
        value.append(textElement('small',entry.Type))
        row.append(name,value)
        if (entry.Numeric) {
          const button = textElement('button','＋ Sensor')
          button.type = 'button'
          if (device.sensors.some(item => item.kind === 'oid' && item.target === entry.OID)) {
            button.disabled = true
            button.textContent = 'Vorhanden'
          }
          button.onclick = () => {
            dialog('OID-Sensor', `<label>Name<input name="label" id="label" required maxlength="256"></label>
              <p id="target"></p>${intervalSelect}<div class="actions"><button class="primary">Sensor hinzufügen</button></div>`,
              fields => createSensors(device,'oid',[entry.OID],fields))
            get('label').value = entry.Name || entry.OID
            get('target').textContent = entry.OID + ' · ' + entry.Type + ' · Rohwert ' + entry.Value
          }
          row.append(button)
        }
        box.append(row)
      }
      filter()
      get('more').hidden = !data.next || root !== input.value.trim()
      get('more').onclick = () => load(false,data.next)
    } catch (error) {
      if (!box.isConnected || current !== revision) return
      if (!cursor) box.textContent = ''
      message(error,get('formError'))
    }
  }
  input.oninput = () => {get('more').hidden = true}
  get('filter').oninput = filter
  get('exact').onclick = () => load(true)
  load(false)
}

function renderSNMP(device, item, data) {
  const status = state(item)
  const traffic = item.kind === 'traffic'
  const last = item.at ? new Date(item.at).toLocaleString('de-DE') : 'ausstehend'
  const path = `/${device.id}/sensors/${item.id}`
  const portState = item.status === 1 ? 'Aktiv' : item.status === 2 ? 'Inaktiv' : 'Unbekannt'
  const views = {rate:'Traffic',usage:'Auslastung',errors:'Fehler',discards:'Verworfen'}
  const view = traffic ? trafficView : 'rate'
  const unit = {usage:'%',errors:'Fehler/s',discards:'Pakete/s'}[view]
  const channels = row => {
    if (view === 'errors') return [row.inErrors,row.outErrors]
    if (view === 'discards') return [row.inDiscards,row.outDiscards]
    if (view === 'usage') return [row.incoming,row.outgoing].map(value =>
      value == null || !item.speed ? null : value * 100 / item.speed)
    return [row.incoming,row.outgoing]
  }
  const dataset = unit ? {...data,points:data.points.map(row => {
    const [incoming,outgoing] = channels(row)
    return {at:row.at,incoming,outgoing}
  })} : data
  const [incoming,outgoing] = channels(item)
  const show = value => unit ? format(value,unit) : bandwidth(value)
  const total = item.incoming == null || item.outgoing == null ? null : item.incoming + item.outgoing
  const stats = traffic ? `<div><span class="in">↓ Empfang</span><strong>${show(incoming)}</strong></div>
    <div><span class="out">↑ Versand</span><strong>${show(outgoing)}</strong></div>
    ${view === 'rate' ? `<div><span>Gesamt</span><strong>${bandwidth(total)}</strong></div>` : ''}
    <div><span>Port</span><strong>${portState}</strong></div>
    <div><span>Geschwindigkeit</span><strong>${bandwidth(item.speed || null)}</strong></div>`
    : `<div><span>Rohwert</span><strong>${format(item.incoming,'')}</strong></div>`
  get('detail').innerHTML = `<div class="row"><div><small>SNMPv2c · alle ${item.interval} s</small>
    <h2><span id="sensorTitle"></span><span class="badge ${status}">${states[status]}</span></h2></div>
    <div class="ranges">${[1,24,168].map(value =>
      `<button data-hours="${value}" aria-pressed="${hours === value}">${value === 168 ? '7 Tage' : value + ' Std.'}</button>`).join('')}</div></div>
    <div class="legend">${stats}</div><p id="problem"></p>
    ${traffic ? `<div class="ranges metrics">${Object.entries(views).map(([key,title]) =>
      `<button data-view="${key}" aria-pressed="${key === view}">${title}</button>`).join('')}</div>` : ''}
    ${graph(dataset,item.interval,item.kind,unit)}
    <div class="actions"><small>Letzte Messung · ${last}</small>
    <button id="edit">Bearbeiten</button>
    <button id="now" ${item.paused || item.busy ? 'disabled' : ''}>${item.busy ? 'Misst …' : 'Jetzt prüfen'}</button>
    <button id="pause">${item.paused ? 'Fortsetzen' : 'Pausieren'}</button>
    <button id="remove">Sensor löschen</button></div>`
  get('sensorTitle').textContent = sensorTitle(item)
  get('problem').textContent = item.problem || (traffic && !item.paused && item.incoming == null ? 'Die Datenrate erscheint nach zwei gültigen Messungen.' : '')
  document.querySelectorAll('[data-hours]').forEach(button => {
    button.onclick = () => { hours = Number(button.dataset.hours); refresh() }
  })
  document.querySelectorAll('[data-view]').forEach(button => {
    button.onclick = () => {
      trafficView = button.dataset.view
      renderSNMP(device,item,data)
    }
  })
  get('edit').onclick = () => {
    dialog(sensorTitle(item), intervalSelect + '<div class="actions"><button class="primary">Speichern</button></div>',
      fields => action(path,'PUT',{interval:Number(fields.get('interval')),paused:item.paused}))
    get('interval').value = item.interval
  }
  get('now').onclick = () => action(path,'PUT',{now:true})
  get('pause').onclick = () => action(path,'PUT',{interval:item.interval,paused:!item.paused})
  get('remove').onclick = () => {
    if (confirm('Sensor und alle zugehörigen Messwerte unwiderruflich löschen?')) action(path,'DELETE',undefined,() => {activeSensor = null})
  }
}
