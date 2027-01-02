const templateTypes = {
  ping:'Ping',tcp:'TCP-Port',dns:'DNS-Abfrage',uptime:'SNMP · Betriebszeit',cpu:'SNMP · CPU',ram:'SNMP · RAM',disk:'SNMP · Festplatte',
  traffic:'SNMP · Traffic',oid:'SNMP · OID',ssh_cpu:'SSH · CPU',ssh_ram:'SSH · RAM',
  ssh_disk:'SSH · Festplatte',ssh_service:'SSH · Dienst',certificate:'HTTPS · Zertifikat',content:'HTTPS · Inhalt'
}

function templateSpec(device,item) {
  const spec = {kind:item.kind || 'ping',interval:item.interval}
  if (['traffic','disk','ram'].includes(item.kind)) spec.target = item.label
  if (['ssh_disk','ssh_service','oid'].includes(item.kind)) spec.target = item.target
  if (item.kind === 'oid') spec.label = item.label
  if (item.network) spec.network = {...item.network}
  if (item.webConfig) {
    spec.config = {...item.webConfig}
    if (spec.config.host.toLowerCase() === device.address.toLowerCase()) spec.config.host = ''
  }
  return spec
}

function specTitle(spec) {
  if (spec.network) {
    const config = spec.network
    const query = spec.kind === 'dns' ? config.name + ' · ' + config.record + ' · ' : ''
    return templateTypes[spec.kind] + ' · ' + query + 'Port ' + config.port
  }
  const config = spec.config
  const target = config ? (config.host || 'Geräteadresse') + ':' + config.port + (config.path || '') : spec.target
  return templateTypes[spec.kind] + (target ? ' · ' + target : '')
}

function templateAPI(path,method,body) {
  return request(path,method,body,'/api')
}

function showTemplate(template) {
  const summary = get('templateSummary')
  summary.replaceChildren()
  if (!template) return
  const specs = template.sensors
  const tags = node('div','specTags')
  for (const spec of specs) tags.append(node('span','',specTitle(spec) + ' · ' + spec.interval + ' s'))
  summary.append(tags)
  if (specs.some(spec => ['uptime','ram','disk','cpu','traffic','oid'].includes(spec.kind))) {
    summary.append(textElement('small','SNMP nutzt den Zugang am Gerät oder in der Zielgruppe. Fehlende Messziele werden übersprungen.'))
  }
  if (specs.some(spec => spec.kind.startsWith('ssh_'))) {
    summary.append(textElement('small','SSH startet bis zur Bestätigung des Hostschlüssels pausiert.'))
  }
}

function templateMenu(templates,selected,change) {
  const menu = get('templateChoice')
  for (const template of templates) menu.append(new Option(template.name,template.id))
  menu.value = String(selected)
  const current = () => templates.find(template => template.id === Number(menu.value))
  menu.onchange = () => {
    showTemplate(current())
    change?.(current())
  }
  menu.onchange()
  return current
}

function selectionList(items,discovery,initial) {
  const list = get('batchList')
  const rows = items.map(item => {
    const row = node('div','batchRow')
    const label = node('label','check')
    const check = node('input','')
    check.type = 'checkbox'
    check.checked = initial?.id === item.id && !discovery
    check.disabled = !!(item.known || item.conflict)
    const caption = node('span','caption')
    caption.append(textElement('strong',discovery ? item.address : item.name))
    const source = [item.neighbor && 'Nachbartabelle',item.lease && 'DHCP'].filter(Boolean).join(' + ')
    caption.append(textElement('small',discovery ? item.mac + ' · ' + source : item.address + ' · ' + item.group))
    label.append(check,caption)
    row.append(label)
    const name = node('input','')
    if (discovery && !check.disabled) {
      name.value = item.name
      name.maxLength = 64
      name.setAttribute('aria-label','Gerätename für ' + item.address)
      name.oninput = () => { check.checked = true; update() }
      row.append(name)
    } else if (check.disabled) {
      row.append(node('small',item.conflict ? 'batchWarning' : '',item.conflict ? 'Mehrere MAC-Adressen' : 'Vorhanden · ' + item.known))
    }
    check.onchange = update
    list.append(row)
    return {item,check,row,name}
  })
  const all = get('batchAll')
  function update() {
    const visible = rows.filter(entry => !entry.row.hidden && !entry.check.disabled)
    const checked = visible.filter(entry => entry.check.checked).length
    all.disabled = !visible.length
    all.checked = !!checked && checked === visible.length
    all.indeterminate = !!checked && !all.checked
    const count = rows.filter(entry => entry.check.checked).length
    get('batchCount').textContent = count + ' von ' + rows.length + ' ausgewählt'
    get('batchStart').disabled = !count
    for (const {check,name} of rows) name.required = check.checked
  }
  all.onchange = () => {
    for (const {row,check} of rows) if (!row.hidden && !check.disabled) check.checked = all.checked
    update()
  }
  if (!discovery) get('batchSearch').oninput = event => {
    const filter = event.target.value.trim().toLowerCase()
    for (const {item,row} of rows) row.hidden = ![item.name,item.group,item.address].some(value => value.toLowerCase().includes(filter))
    update()
  }
  update()
  if (!items.length) list.append(node('p','batchEmpty',discovery ? 'Keine Geräte gefunden. Netzfilter und Datenquellen prüfen.' : 'Noch keine Geräte angelegt.'))
  return () => rows.filter(entry => entry.check.checked).map(({item,name}) =>
    discovery ? {address:item.address,mac:item.mac,name:name.value.trim()} : item)
}

const batchPicker = `<div class="batchHeader"><label class="check"><input type="checkbox" id="batchAll">Alle sichtbaren auswählen</label>
  <small id="batchCount" aria-live="polite"></small></div><div class="batchScroll" id="batchList"></div>`

let nextInventoryRead = 0

async function updateDiscoveryCount() {
  if (Date.now() < nextInventoryRead) return
  nextInventoryRead = Date.now() + 60000
  const badge = get('discoveryCount')
  try {
    const {count} = await templateAPI('/discovery?summary=1')
    badge.textContent = count + ' neu'
    badge.hidden = !count
  } catch {
    badge.hidden = true
  }
}

async function openDiscovery() {
  dialog('Geräte erkennen',`<p>Private IPv4-Adressen aus der Linux-Nachbartabelle und optionalen DHCP-Leases. Ein Eintrag bestätigt keine aktuelle Erreichbarkeit.</p>
    <div class="tools"><input type="text" id="network" placeholder="Alle Netze oder z. B. 192.168.1.0/24" aria-label="IPv4-Netz">
      <button type="button" id="readInventory">Neu einlesen</button></div>
    <div id="discoveryInfo" role="status"></div>
    ${batchPicker}
    <div class="batchFields"><label>Zielgruppe<input id="batchGroup" list="batchGroups" required maxlength="48" value="Netzwerk"></label>
      <datalist id="batchGroups"></datalist>
      <label>Gerätevorlage<select id="templateChoice"><option value="0">Ohne Sensoren</option></select></label></div>
    <div id="templateSummary"></div>
    <div class="actions"><small>Nur neue Geräte werden angelegt.</small><button class="primary" id="batchStart" disabled>Auswahl übernehmen</button></div>`,async () => {
    const items = chosen()
    const group = get('batchGroup').value.trim()
    const template = current()
    if (!items.length || !group || items.some(item => !item.name)) return message(new Error('Bitte Geräte, Namen und Zielgruppe prüfen.'),get('formError'))
    const form = modal.querySelector('form')
    const enabled = form.querySelectorAll(':enabled')
    enabled.forEach(control => control.disabled = true)
    try {
      const created = await templateAPI('/discovery','POST',{group,items})
      nextInventoryRead = 0
      if (form.isConnected && modal.open) runTemplate(created.map(item => ({...item,group})),template,items.length)
      else refresh()
    } catch (error) {
      enabled.forEach(control => control.disabled = false)
      if (form.isConnected) message(error,get('formError'))
    }
  })
  modal.classList.add('wide')
  const button = get('readInventory')
  const network = get('network')
  const info = get('discoveryInfo')
  const list = get('batchList')
  let chosen = () => []
  let current
  for (const group of new Set(devices.map(item => item.group))) get('batchGroups').append(new Option(group))
  async function load() {
    message(null,get('formError'))
    button.disabled = network.disabled = get('batchStart').disabled = get('batchAll').disabled = true
    info.textContent = 'Geräteliste wird eingelesen …'
    chosen = () => []
    list.replaceChildren()
    get('batchCount').textContent = ''
    try {
      if (!current) {
        const templates = await templateAPI('/templates')
        if (!button.isConnected) return
        current = templateMenu(templates,-1)
      }
      const result = await templateAPI('/discovery?network=' + encodeURIComponent(network.value.trim()))
      if (!button.isConnected) return
      info.textContent = result.warnings.join(' ')
      chosen = selectionList(result.items,true)
    } catch (error) {
      info.textContent = ''
      if (button.isConnected) message(error,get('formError'))
    } finally {
      button.disabled = network.disabled = false
    }
  }
  button.onclick = load
  network.onkeydown = event => {
    if (event.key === 'Enter') { event.preventDefault(); load() }
  }
  network.oninput = () => {
    chosen = () => []
    list.replaceChildren()
    get('batchStart').disabled = get('batchAll').disabled = true
    get('batchCount').textContent = ''
    info.textContent = 'Netzfilter mit „Neu einlesen“ anwenden.'
  }
  await load()
}

async function openTemplates(device,selected = -1) {
  dialog('Gerätevorlagen',`<div class="tools templateBar"><select aria-label="Gerätevorlage" id="templateChoice" disabled></select>
    <button type="button" id="editTemplate" disabled>Bearbeiten</button>
    <button type="button" id="newTemplate">Neue Vorlage</button></div>
    <div id="templateSummary"></div>
    <h3>Auf Geräte anwenden</h3>
    <input id="batchSearch" type="search" placeholder="Gerät, IP oder Gruppe" aria-label="Geräte filtern">
    ${batchPicker}
    <div class="actions"><small>Vorhandene Sensoren bleiben unverändert.</small>
      <button class="primary" id="batchStart" disabled>Vorlage anwenden</button></div>`,() => runTemplate(chosen(),current()))
  modal.classList.add('wide')
  const menu = get('templateChoice')
  get('newTemplate').onclick = () => editTemplate(null,null,device)
  let current,chosen
  try {
    const templates = await templateAPI('/templates')
    if (!menu.isConnected) return
    menu.disabled = get('editTemplate').disabled = false
    current = templateMenu(templates,selected,template => {
      get('editTemplate').textContent = template.id < 0 ? 'Kopie erstellen' : 'Bearbeiten'
    })
    get('editTemplate').onclick = () => editTemplate(current(),null,device)
    chosen = selectionList(device ? [device,...devices.filter(item => item.id !== device.id)] : devices,false,device)
  } catch (error) {
    if (menu.isConnected) message(error,get('formError'))
  }
}

function editTemplate(template,source,device = source) {
  const edit = template?.id > 0
  dialog(edit ? 'Vorlage bearbeiten' : 'Neue Gerätevorlage',`<label>Vorlagenname<input id="templateName" required maxlength="64" placeholder="z. B. Linux-Webserver"></label>
    <p>Wähle die Sensoren und ihre Intervalle. Zugänge, Hostschlüssel, Pausen und Messwerte werden nicht übernommen.</p>
    <div class="batchScroll" id="specList"></div>
    <div class="tools specTools"><select aria-label="Sensortyp" id="specType"></select>
      <input id="specTarget" aria-label="Messziel" maxlength="256" hidden><button type="button" id="specAdd">Hinzufügen</button></div>
    <div id="specNetwork"></div>
    <small>Weitere Messziele und HTTPS-Einstellungen lassen sich am Gerät über „Als Vorlage speichern“ übernehmen. Pfade und erwartete Inhalte vorher auf vertrauliche Daten prüfen.</small>
    <div class="actions"><button type="button" id="templateDelete" hidden>Löschen</button>
    <button type="button" id="templateBack">Zurück</button><button class="primary">Vorlage speichern</button></div>`,() => save(false))
  modal.classList.add('wide')
  const name = get('templateName')
  name.value = source ? source.name : edit ? template.name : template ? template.name + ' · Kopie' : ''
  const list = get('specList')
  const rows = []
  function add(spec,enabled = true) {
    const row = node('div','batchRow')
    const label = node('label','check')
    const check = node('input','')
    check.type = 'checkbox'
    check.checked = enabled
    const caption = node('span','caption',specTitle(spec))
    if (spec.network?.expected) caption.append(textElement('small','Erwartet · ' + spec.network.expected))
    if (spec.config?.expected) caption.append(textElement('small','Erwartet · ' + spec.config.expected))
    label.append(check,caption)
    const interval = node('select','')
    interval.setAttribute('aria-label','Intervall für ' + specTitle(spec))
    for (const seconds of [30,60,300]) interval.append(new Option(seconds + ' Sekunden',seconds))
    interval.value = String(spec.interval)
    interval.onchange = () => check.checked = true
    rows.push({check,interval,spec})
    row.append(label,interval)
    list.append(row)
  }
  if (source) {
    for (const item of sensorList(source)) add(templateSpec(source,item),!item.paused)
  } else {
    for (const spec of template?.sensors || [{kind:'ping',interval:60}]) add(spec)
  }
  const type = get('specType')
  const target = get('specTarget')
  const hints = {disk:'Speichername',traffic:'Schnittstellenname',oid:'Numerische OID',ssh_disk:'Einhängepunkt, z. B. /',ssh_service:'z. B. nginx.service'}
  for (const [kind,title] of Object.entries(templateTypes)) if (kind !== 'content') type.append(new Option(title,kind))
  type.value = 'uptime'
  type.onchange = () => {
    get('specNetwork').innerHTML = networkNames[type.value] ? networkFields(type.value,false,true) : ''
    target.hidden = !hints[type.value]
    target.value = ''
    target.placeholder = hints[type.value] || ''
  }
  get('specAdd').onclick = () => {
    const spec = {kind:type.value,interval:60}
    if (!target.hidden) {
      spec.target = target.value.trim()
      if (!spec.target) return message(new Error('Bitte ein Messziel angeben.'),get('formError'))
    }
    if (networkNames[spec.kind]) {
      spec.network = networkValues(spec.kind,new FormData(type.form))
      if (!spec.network.port || (spec.kind === 'dns' && !spec.network.name)) return message(new Error('Bitte das Messziel vervollständigen.'),get('formError'))
    }
    if (spec.kind === 'certificate') spec.config = {port:443,warning:30,critical:7}
    message(null,get('formError'))
    add(spec)
    list.scrollTop = list.scrollHeight
    target.value = ''
  }
  get('templateBack').onclick = () => openTemplates(device,template?.id)
  get('templateDelete').hidden = !edit
  get('templateDelete').onclick = () => {
    if (confirm('Vorlage löschen? Bereits angelegte Sensoren bleiben erhalten.')) save(true)
  }
  async function save(remove) {
    const sensors = rows.filter(row => row.check.checked).map(({spec,interval}) => ({...spec,interval:Number(interval.value)}))
    const path = '/templates' + (edit ? '/' + template.id : '')
    const revision = template?.revision
    const buttons = list.closest('form').querySelectorAll('button')
    buttons.forEach(button => button.disabled = true)
    try {
      const result = await templateAPI(path,remove ? 'DELETE' : edit ? 'PUT' : 'POST',remove ? {revision} : {name:name.value,revision,sensors})
      if (list.isConnected && modal.open) openTemplates(device,remove ? -1 : result.id)
    } catch (error) {
      if (list.isConnected) message(error,get('formError'))
      buttons.forEach(button => button.disabled = false)
    }
  }
}

async function runTemplate(items,template,requested) {
  dialog('Ergebnis',`<p id="importResult"></p><h3 id="jobTitle"></h3>
    <progress id="jobProgress"></progress><p id="jobSummary" role="status"></p>
    <div id="jobResults" class="batchScroll"></div>
    <div class="actions"><small id="jobNote"></small><button type="button" id="stopJob">Anhalten</button>
    <button type="button" class="primary" id="finishJob" hidden>Fertig</button></div>`,() => {})
  modal.classList.add('wide')
  const progress = get('jobProgress')
  const summary = get('jobSummary')
  const title = get('jobTitle')
  const results = get('jobResults')
  const stop = get('stopJob')
  const finish = get('finishJob')
  const note = get('jobNote')
  if (requested != null) get('importResult').textContent = items.length + ' neu angelegt · ' + (requested-items.length) + ' bereits vorhanden'
  progress.max = items.length || 1
  progress.value = 0
  let next = 0,added = 0,existing = 0,paused = 0,failed = 0,stopped = false
  function halt() {
    stopped = true
    stop.disabled = true
    note.textContent = 'Laufende Anfragen werden abgeschlossen.'
  }
  stop.onclick = halt
  finish.onclick = () => modal.close()
  function update() {
    title.textContent = template ? template.name + ' · ' + progress.value + ' von ' + items.length + (items.length === 1 ? ' Gerät bearbeitet' : ' Geräten bearbeitet') : 'Ohne Sensoren'
    summary.textContent = template ? added + (added === 1 ? ' Sensor neu' : ' Sensoren neu') + ' · davon ' + paused + ' pausiert · ' + existing + ' bereits vorhanden · ' + failed + (failed === 1 ? ' Gerät mit Hinweisen' : ' Geräte mit Hinweisen') : ''
  }
  function report(item,description,warning) {
    const row = node('div','batchReport')
    const link = linkTo(item.id,item.name + ' · ' + item.address,'')
    link.onclick = () => modal.close()
    row.append(link,node('small',warning ? 'batchWarning' : '',description))
    if (warning) results.prepend(row)
    else results.append(row)
  }
  async function worker() {
    while (!stopped && modal.open && progress.isConnected && next < items.length) {
      const item = items[next++]
      try {
        const result = await request('/' + item.id + '/template','POST',{
          template:template.id,revision:template.revision,sensors:template.copy,address:item.address,group:item.group
        })
        added += result.added
        existing += result.existing
        paused += result.paused
        if (result.issues.length) failed++
        report(item,result.added + ' neu · ' + result.existing + ' vorhanden. ' + result.issues.join(' '),result.issues.length)
      } catch (error) {
        failed++
        report(item,error.status ? error.message : 'Ergebnis unbekannt. Bestand prüfen und Vorlage bei Bedarf erneut anwenden.',true)
      }
      progress.value++
      update()
    }
  }
  update()
  if (template && items.length) {
    note.textContent = 'Schließen hält die Verarbeitung nach den laufenden Geräten an.'
    await Promise.all([worker(),worker(),worker()])
  } else {
    for (const item of items) report(item,'Gerät angelegt',false)
    progress.hidden = true
  }
  note.textContent = stopped && next < items.length ? (items.length-next) + ' Geräte noch ohne Bearbeitung.' : ''
  stop.hidden = true
  finish.hidden = false
  await refresh()
}
