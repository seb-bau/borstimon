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

const resourceNames = {cpu:'CPU', ram:'Arbeitsspeicher', disk:'Festplatten', uptime:'Betriebszeit'}

function bytes(value) {
  if (value == null) return '—'
  const scale = Math.min(5, Math.floor(Math.log2(Math.max(1,value)) / 10))
  return format(value / 1024 ** scale, ['B','KiB','MiB','GiB','TiB','PiB'][scale])
}

function duration(value) {
  if (value == null) return '—'
  const days = Math.floor(value / 86400)
  const clock = [3600,60,1].map((factor,index) =>
    String(Math.floor(value / factor) % (index ? 60 : 24)).padStart(2,'0')).join(':')
  return (days ? days + (days === 1 ? ' Tag ' : ' Tage ') : '') + clock
}

function resourceStats(item) {
  const kind = item.kind.replace(/^ssh_/,'')
  const stat = (title, value) => `<div><span>${title}</span><strong>${value}</strong></div>`
  if (kind === 'service') return stat('Dienststatus',serviceStates[item.status] || '—') + stat('Verlauf','Anteil aktiv in %')
  if (kind === 'uptime') return stat('Betriebszeit',duration(item.incoming))
  if (kind === 'cpu') return stat('CPU-Auslastung',format(item.incoming,'%')) +
    (item.processors ? stat('Logische Prozessoren',item.processors) : '')
  if (kind === 'disk' || kind === 'ram') {
    const free = item.capacity == null || item.used == null ? null : item.capacity - item.used
    return stat('Belegung',format(item.incoming,'%')) + stat('Belegt',bytes(item.used)) +
      stat('Frei',bytes(free)) + stat('Gesamt',bytes(item.capacity))
  }
  return stat('Rohwert',format(item.incoming,''))
}

function sensorTitle(item) {
  if (!item.kind) return 'Ping'
  if (item.network) return item.label
  if (webNames[item.kind]) return webNames[item.kind] + ' · ' + item.target
  const kind = item.kind.replace(/^ssh_/,'')
  if (kind === 'service') return item.label
  if (kind === 'disk') return 'Festplatte · ' + item.label
  if (kind === 'ram') return 'RAM · ' + item.label
  if (resourceNames[kind]) return item.label
  return (item.kind === 'traffic' ? 'Traffic · ' : 'OID · ') + item.label
}

function sensorPicker(device) {
  dialog('Sensor hinzufügen', `<div class="picker">
    <div class="basicChecks"><button type="button" id="pickPing">Ping · ICMP</button>
      <button type="button" id="pickTCP">TCP-Port</button><button type="button" id="pickDNS">DNS-Abfrage</button></div>
    <div class="protocols"><div><h3>SSH · Linux</h3>
    ${Object.entries(linuxNames).map(([kind,name]) =>
      `<button type="button" data-linux="${kind}">${name}</button>`).join('')}
    <h3>HTTPS</h3>
    ${Object.entries(webNames).map(([kind,name]) =>
      `<button type="button" data-web="${kind}">${name}</button>`).join('')}
    </div><div><h3>${device.port ? (device.snmpVersion === '3' ? 'SNMPv3' : 'SNMPv2c') : 'SNMP · v2c / v3'}</h3>
    ${Object.entries(resourceNames).map(([kind,name]) =>
      `<button type="button" data-resource="${kind}">${name}</button>`).join('')}
    <button type="button" id="pickPorts">Schnittstellen und Traffic</button>
    <button type="button" id="pickOID">OID im Browser auswählen</button>
    </div></div></div>`, () => {})
  modal.classList.add('wide')
  for (const button of modal.querySelectorAll('[data-web]')) {
    button.onclick = () => webDialog(device,button.dataset.web)
  }
  for (const button of modal.querySelectorAll('[data-linux]')) {
    button.onclick = () => pickLinux(device,button.dataset.linux)
  }
  if (device.interval) {
    get('pickPing').disabled = true
    get('pickPing').textContent += ' (vorhanden)'
  }
  get('pickPing').onclick = () => pingDialog(device)
  get('pickTCP').onclick = () => networkDialog(device,'tcp')
  get('pickDNS').onclick = () => networkDialog(device,'dns')
  for (const button of modal.querySelectorAll('[data-resource]')) {
    button.onclick = () => withAccess(device, item => resourceDialog(item,button.dataset.resource))
  }
  get('pickPorts').onclick = () => withAccess(device, portDialog)
  get('pickOID').onclick = () => withAccess(device, browserDialog)
}

function withAccess(device, next) {
  if (device.port) next(device)
  else credentials(device, next)
}

function accessFields(port) {
  return `<div class="alarmFields"><label>SNMP-Version<select name="version" id="snmpVersion">
    <option value="3">SNMPv3</option><option value="2c">SNMPv2c</option></select></label>
    <label>UDP-Port<input type="number" name="port" min="1" max="65535" required value="${port || 161}"></label></div>
    <div id="snmpFields"></div>`
}

function accessEditor(version) {
  const selector = get('snmpVersion')
  selector.value = version || '3'
  selector.onchange = () => {
    const fields = get('snmpFields')
    if (selector.value === '2c') {
      fields.innerHTML = `<label>Lese-Community<input type="password" name="community" required maxlength="255" autocomplete="off"></label>
        <p>SNMPv2c überträgt die Community im Klartext. Verwende einen eigenen Lesezugang im Verwaltungsnetz.</p>`
      return
    }
    fields.innerHTML = `<div class="alarmFields">
      <label>Benutzername<input name="user" autocomplete="off" maxlength="32" required></label>
      <label>Kontext (optional)<input name="context" autocomplete="off" maxlength="32"></label>
      <label>Authentifizierung<select name="auth"><option value="SHA256">SHA-256</option>
        <option value="SHA384">SHA-384</option><option value="SHA512">SHA-512</option>
        <option value="SHA224">SHA-224</option><option value="SHA">SHA-1</option></select></label>
      <label>Passwort für Anmeldung<input type="password" name="authPassword" required maxlength="255" autocomplete="new-password"></label>
      <label>Verschlüsselung<select name="privacy" id="snmpPrivacy"><option value="AES">AES-128</option>
        <option value="AES192">AES-192</option><option value="AES256">AES-256</option><option value="none">Keine</option></select></label>
      <label>Passwort für Verschlüsselung<input name="privacyPassword" type="password" required maxlength="255" autocomplete="new-password"></label>
      </div><small id="snmpMode"></small>`
    const privacy = get('snmpPrivacy')
    privacy.onchange = () => {
      const field = privacy.form.elements.privacyPassword
      field.disabled = field.parentElement.hidden = privacy.value === 'none'
      get('snmpMode').textContent = field.disabled ? 'authNoPriv · Die Messwerte werden unverschlüsselt übertragen.' : 'authPriv · Beide Passwörter müssen mindestens 8 Byte lang sein.'
    }
    privacy.onchange()
  }
  selector.onchange()
}

function snmpValues(fields) {
  const version = fields.get('version')
  const settings = {version,port:Number(fields.get('port'))}
  const keys = version === '3' ? ['user','context','auth','authPassword','privacy','privacyPassword'] : ['community']
  for (const key of keys) if (fields.has(key)) settings[key] = fields.get(key)
  return settings
}

function groupCredentials(group, after) {
  const members = devices.filter(item => item.group === group)
  const inherited = members.filter(item => !item.ownAccess)
  const port = members[0].groupPort
  dialog('SNMP · Gruppe ' + group, `
    <p>Der Zugang gilt für ${inherited.length} von ${members.length} Geräten und für neue Gruppenmitglieder.
    Eigene Gerätezugänge bleiben erhalten.</p>
    <label>Zugang testen an<select name="member" id="member"></select></label>
    ${accessFields(port)}
    <div class="actions"><button class="primary">Prüfen und für Gruppe speichern</button>
    ${port ? '<button id="clearGroup" type="button">Gruppenzugang entfernen</button>' : ''}</div>`,
    fields => action('/' + fields.get('member') + '/group-snmp', 'PUT',
      snmpValues(fields), () => after?.(Number(fields.get('port')),fields.get('version'))))
  accessEditor(members[0].groupVersion)
  for (const item of members) get('member').append(new Option(item.name + ' · ' + item.address,item.id))
  get('member').value = (inherited.find(item => item.id === selected) || inherited[0] || members[0]).id
  if (port) get('clearGroup').onclick = () => {
    if (confirm('SNMP-Zugang der Gruppe „' + group + '“ entfernen?')) action('/' + get('member').value + '/group-snmp','DELETE')
  }
}

function credentials(device, next) {
  const path = '/' + device.id + '/snmp'
  dialog('SNMP · ' + device.name, `
    <p id="accessInfo"></p>${accessFields(device.port)}
    <div class="actions"><button class="primary">Prüfen und für Gerät speichern</button>
    ${device.ownAccess ? `<button type="button" id="inherit">${device.groupPort ? 'Von Gruppe erben' : 'Zugang entfernen'}</button>` : ''}
    <button type="button" id="manageGroup">Gruppenzugang bearbeiten</button></div>`, fields => {
    const port = Number(fields.get('port'))
    action(path, 'PUT', snmpValues(fields), () => {
      if (next) next({...device, port, ownAccess:true,snmpVersion:fields.get('version')})
    })
  })
  accessEditor(device.snmpVersion)
  get('accessInfo').textContent = device.ownAccess ? 'Dieses Gerät verwendet einen eigenen Zugang.'
    : device.groupPort ? 'Geerbt von „' + device.group + '“. Speichern überschreibt den Zugang für dieses Gerät.'
    : 'Speichere einen eigenen Zugang oder richte ihn für die Gruppe ein.'
  get('manageGroup').onclick = () => groupCredentials(device.group, (port,version) => {
    if (next) next({...device, port, groupPort:port,snmpVersion:version,groupVersion:version})
  })
  if (device.ownAccess) get('inherit').onclick = () => {
    if (confirm(device.groupPort ? 'Eigenen Zugang löschen und den Gruppenzugang übernehmen?' : 'Eigenen Zugang entfernen?')) action(path,'DELETE')
  }
}

async function resourceDialog(device, kind) {
  const linux = Boolean(linuxNames[kind])
  const filterable = kind === 'ssh_service' || kind === 'ssh_disk'
  dialog((linuxNames[kind] || resourceNames[kind]) + ' · ' + device.name, `
    ${filterable ? '<input type="search" id="searchTarget" placeholder="Nach Namen filtern" aria-label="Messziele filtern">' : ''}
    <div class="results" id="resources">Messwerte werden abgefragt …</div>
    ${intervalSelect}
    <div class="actions"><button class="primary" id="saveResource" disabled>Sensor hinzufügen</button></div>`,
    fields => createSensors(device,kind,fields.getAll('target'),fields))
  if (filterable) modal.classList.add('wide')
  const box = get('resources')
  const save = get('saveResource')
  try {
    const choices = await request('/' + device.id + (linux ? '/ssh' : '/snmp') + '/resources?kind=' + kind)
    if (!box.isConnected || !modal.open) return
    box.replaceChildren()
    const update = () => {
      const count = box.querySelectorAll(':checked').length
      save.disabled = !count || count > 256
      save.textContent = count > 256 ? 'Maximal 256 pro Auswahl' : count > 1 ? count + ' Sensoren hinzufügen' : 'Sensor hinzufügen'
    }
    for (const choice of choices) {
      const row = document.createElement('label')
      row.className = 'port'
      const check = document.createElement('input')
      check.type = 'checkbox'
      check.name = 'target'
      check.value = choice.Target
      check.disabled = device.sensors.some(item => item.kind === kind && item.target === choice.Target)
      check.checked = !check.disabled && choices.length === 1
      check.onchange = update
      row.append(check, textElement('span',choice.Name), textElement('span',choice.Capacity ? bytes(choice.Capacity) : choice.State || ''),
        textElement('span',check.disabled ? 'Vorhanden' : ''))
      box.append(row)
    }
    if (filterable) {
      const filter = get('searchTarget')
      filter.oninput = () => {
        for (const row of box.children) row.hidden = !row.textContent.toLowerCase().includes(filter.value.toLowerCase())
      }
      filter.oninput()
    }
    if (kind === 'uptime' && choices[0].Name === 'SNMP-Laufzeit') {
      box.append(textElement('p','Das Gerät meldet nur die Laufzeit des SNMP-Dienstes.'))
    }
    update()
  } catch (error) {
    if (!box.isConnected || !modal.open) return
    const retry = textElement('button','Erneut abfragen')
    retry.type = 'button'
    retry.onclick = () => resourceDialog(device,kind)
    box.replaceChildren(textElement('p',error.message),retry)
    if (linux) {
      const access = textElement('button','SSH-Zugang prüfen')
      access.type = 'button'
      access.onclick = () => trustSSH(device,false,item => resourceDialog(item,kind))
      box.append(access)
    }
  }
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

function renderSensor(device, item, data) {
  const status = state(item)
  const traffic = item.kind === 'traffic'
  const last = item.at ? new Date(item.at).toLocaleString('de-DE') : 'ausstehend'
  const path = `/${device.id}/sensors/${item.id}`
  const portState = item.status === 1 ? 'Aktiv' : item.status === 2 ? 'Inaktiv' : 'Unbekannt'
  const views = {rate:'Traffic',usage:'Auslastung',errors:'Fehler',discards:'Verworfen'}
  const view = traffic ? trafficView : 'rate'
  const uptimeHours = item.kind === 'uptime' && data.points.some(point => point.max?.incoming >= 3600)
  const unit = item.network ? 'ms' : webUnits[item.kind] || (item.kind === 'uptime' ? (uptimeHours ? 'h' : 's') : resourceNames[item.kind] || linuxNames[item.kind] ? '%' : {usage:'%',errors:'Fehler/s',discards:'Pakete/s'}[view])
  const channels = row => {
    if (uptimeHours) return [row.incoming == null ? null : row.incoming / 3600, null]
    if (view === 'errors') return [row.inErrors,row.outErrors]
    if (view === 'discards') return [row.inDiscards,row.outDiscards]
    if (view === 'usage') return [row.incoming,row.outgoing].map(value =>
      value == null || !item.speed ? null : value * 100 / item.speed)
    return [row.incoming,row.outgoing]
  }
  const [incoming,outgoing] = channels(item)
  const show = value => unit ? format(value,unit) : bandwidth(value)
  const total = item.incoming == null || item.outgoing == null ? null : item.incoming + item.outgoing
  const stats = traffic ? `<div><span class="in">↓ Empfang</span><strong>${show(incoming)}</strong></div>
    <div><span class="out">↑ Versand</span><strong>${show(outgoing)}</strong></div>
    ${view === 'rate' ? `<div><span>Gesamt</span><strong>${bandwidth(total)}</strong></div>` : ''}
    <div><span>Port</span><strong>${portState}</strong></div>
    <div><span>Geschwindigkeit</span><strong>${bandwidth(item.speed || null)}</strong></div>`
    : item.network || webNames[item.kind] ? '' : resourceStats(item)
  get('detail').innerHTML = `<div class="row"><div><small>${protocol(item,device)} · alle ${item.interval} s</small>
    <h2><span id="sensorTitle"></span><span class="badge ${status}">${states[status]}</span></h2></div>
    ${rangeButtons()}</div>
    <div class="legend">${stats}</div><p id="problem"></p>
    ${traffic ? `<div class="ranges metrics">${Object.entries(views).map(([key,title]) =>
      `<button data-view="${key}" aria-pressed="${key === view}">${title}</button>`).join('')}</div>` : ''}
    ${graph(data,item.interval,item.kind,unit,view,item.speed)}
    <div class="actions"><small>Letzte Messung · ${last}</small>
    <button id="edit">Bearbeiten</button>
    <button id="now" ${item.paused || item.scheduledOff || item.busy ? 'disabled' : ''}>${item.busy ? 'Misst …' : 'Jetzt prüfen'}</button>
    <button id="pause">${item.paused ? 'Fortsetzen' : 'Pausieren'}</button>
    <button id="remove">Sensor löschen</button></div>`
  if (item.network) renderNetworkStats(item)
  if (webNames[item.kind]) renderWebStats(item)
  get('sensorTitle').textContent = sensorTitle(item)
  get('problem').textContent = item.problem || (traffic && !item.paused && item.incoming == null ? 'Die Datenrate erscheint nach zwei gültigen Messungen.' : '')
  document.querySelectorAll('[data-hours]').forEach(button => {
    button.onclick = () => { hours = Number(button.dataset.hours); refresh() }
  })
  document.querySelectorAll('[data-view]').forEach(button => {
    button.onclick = () => {
      trafficView = button.dataset.view
      renderSensor(device,item,data)
    }
  })
  get('edit').onclick = () => {
    if (item.network) return networkDialog(device,item.kind,item)
    if (webNames[item.kind]) return webDialog(device,item.kind,item)
    dialog(sensorTitle(item), intervalSelect + '<div class="actions"><button class="primary">Speichern</button></div>',
      fields => action(path,'PUT',{interval:Number(fields.get('interval')),paused:item.paused}))
    get('interval').value = item.interval
  }
  get('now').onclick = () => action(path,'PUT',{now:true})
  scheduleButton(item)
  get('pause').onclick = () => action(path,'PUT',{interval:item.interval,paused:!item.paused})
  get('remove').onclick = () => {
    if (confirm('Sensor und alle zugehörigen Messwerte unwiderruflich löschen?')) action(path,'DELETE',undefined,() => {activeSensor = null})
  }
}
