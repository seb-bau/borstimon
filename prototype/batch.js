const selectedRows = new Set()

function batchKey(row) {
  return row.item ? sourceId(row.item) : row.device.id
}

function directorySelection(panel,entries,filtered) {
  const sensors = page === 'sensors'
  const allowed = new Set(entries.map(batchKey))
  for (const id of selectedRows) if (!allowed.has(id)) selectedRows.delete(id)
  const bar = node('div','selectionBar')
  const label = node('label','check')
  const all = node('input','')
  all.type = 'checkbox'
  all.disabled = !filtered.length
  label.append(all,textElement('span','Alle Treffer (' + filtered.length + ')'))
  const count = node('small','')
  count.setAttribute('aria-live','polite')
  const actions = node('div','tools')
  const selected = () => entries.filter(row => selectedRows.has(batchKey(row)))
  const targets = () => selected().map(row => row.device)
  const sensorRows = () => sensors ? selected() : rowsOf(targets())
  const edit = alertButton('Sensoren bearbeiten',() => editSensors(sensorRows()))
  const copy = alertButton('Kopieren',() => copyTargets(selected()))
  const clear = alertButton('Auswahl aufheben',() => { selectedRows.clear(); update() })
  if (!sensors) actions.append(alertButton('Gruppe ändern',() => moveSelection(targets())),
    alertButton('CSV exportieren',() => saveCSV(targets(),'BorstiMon-Geraete.csv')))
  actions.append(edit,copy,clear)
  bar.append(label,count,actions)
  panel.append(bar)
  const boxes = new Map()
  function update() {
    const visible = filtered.filter(row => selectedRows.has(batchKey(row))).length
    all.checked = visible > 0 && visible === filtered.length
    all.indeterminate = visible > 0 && !all.checked
    const total = selectedRows.size
    const hidden = total-visible
    count.textContent = total + ' ausgewählt' + (hidden ? ' · davon ' + hidden + ' ausgeblendet' : '')
    actions.hidden = !total
    edit.disabled = !sensors && !targets().some(item => sensorList(item).length)
    copy.hidden = !sensors || devices.length < 2 || new Set(targets().map(device => device.id)).size !== 1
    for (const [id,box] of boxes) box.checked = selectedRows.has(id)
  }
  all.onchange = () => {
    for (const row of filtered) {
      if (all.checked) selectedRows.add(batchKey(row))
      else selectedRows.delete(batchKey(row))
    }
    update()
  }
  update()
  return (element,row) => {
    const box = node('input','rowChoice')
    const id = batchKey(row)
    box.type = 'checkbox'
    box.checked = selectedRows.has(id)
    box.setAttribute('aria-label',row.device.name + ' · ' + (sensors ? sensorTitle(row.item) : row.device.address) + ' auswählen')
    box.onchange = () => {
      if (box.checked) selectedRows.add(id)
      else selectedRows.delete(id)
      update()
    }
    boxes.set(id,box)
    element.prepend(box)
  }
}

function reviewSelection(rows) {
  const details = get('selectionReview')
  details.append(textElement('summary',rows.length + (rows[0].item ? (rows.length === 1 ? ' Sensor' : ' Sensoren') : (rows.length === 1 ? ' Gerät' : ' Geräte')) + ' in der Auswahl'))
  const list = node('div','batchScroll')
  for (const {device,item} of rows) {
    const line = node('div','batchReport')
    line.append(textElement('strong',device.name),textElement('small',item ? sensorTitle(item) + ' · ' + item.interval + ' s' + (item.paused ? ' · pausiert' : '') : device.group + ' · ' + device.address))
    list.append(line)
  }
  details.append(list)
}

async function submitBatch(form,task,done) {
  const enabled = form.querySelectorAll(':enabled')
  enabled.forEach(field => field.disabled = true)
  try {
    const result = await task()
    if (form.isConnected && modal.open) done(result)
    else refresh()
  } catch (error) {
    enabled.forEach(field => field.disabled = false)
    if (form.isConnected) message(error.status ? error : new Error('Ergebnis unbekannt. Bitte Bestand aktualisieren und prüfen.'),get('formError'))
  }
}

function batchDone(total,changed) {
  selectedRows.clear()
  lastView = null
  dialog('Bearbeitung abgeschlossen',`<p>${changed} geändert · ${total-changed} unverändert</p>
    <div class="actions"><button class="primary">Fertig</button></div>`,() => modal.close())
  refresh()
}

function editSensors(rows) {
  if (!rows.length) return
  dialog('Sensoren bearbeiten',`<details id="selectionReview"></details>
    <div class="batchFields"><label>Messungen<select name="paused">
      <option value="">Unverändert</option><option value="yes">Pausieren</option><option value="no">Fortsetzen</option></select></label>
    <label>Intervall<select name="interval"><option value="">Unverändert</option>
      <option value="30">30 Sekunden</option><option value="60">1 Minute</option><option value="300">5 Minuten</option></select></label></div>
    <label>Zeitplan<select name="schedule" id="batchSchedule"><option value="">Unverändert</option>
      <option value="0">Zuordnung entfernen</option></select></label>
    <small>Messwerte bleiben erhalten. Beim Fortsetzen gelten weiterhin die zugeordneten Zeitpläne.</small>
    <div class="actions"><button class="primary" id="applySensors" disabled>Übernehmen</button></div>`,fields => {
    const body = {sources:rows.map(batchKey)}
    if (fields.get('interval')) body.interval = Number(fields.get('interval'))
    if (fields.get('paused')) body.paused = fields.get('paused') === 'yes'
    if (fields.get('schedule')) body.schedule = Number(fields.get('schedule'))
    if (Object.keys(body).length === 1) return
    if (body.paused === false && !confirm('Messungen für die ausgewählten Sensoren fortsetzen? Prüfe vorher Zugänge, SSH-Hostschlüssel und kopierte Messziele.')) return
    submitBatch(form,() => templateAPI('/batch/sensors','PUT',body),result => batchDone(rows.length,result.changed))
  })
  reviewSelection(rows)
  const schedule = get('batchSchedule')
  const form = schedule.form
  form.onchange = () => {
    get('applySensors').disabled = !Array.from(form.querySelectorAll('select')).some(field => field.value)
  }
  templateAPI('/alerts/schedules').then(plans => {
    if (schedule.isConnected) for (const plan of plans) schedule.append(new Option(plan.name,plan.id))
  }).catch(error => {
    if (schedule.isConnected) message(error,get('formError'))
  })
}

function emptyGroups(items,all,group) {
  const moved = new Set(items.map(item => item.id))
  const remaining = new Set(all.filter(item => !moved.has(item.id)).map(item => item.group))
  return [...new Set(items.map(item => item.group))].filter(name => name !== group && !remaining.has(name))
}

function moveSelection(items) {
  dialog('Gruppe ändern',`<details id="selectionReview"></details>
    <label>Zielgruppe<input id="moveGroup" list="moveGroups" maxlength="48" placeholder="Gruppe wählen oder neu anlegen" required></label>
    <datalist id="moveGroups"></datalist>
    <p>Die Geräte übernehmen die Zugänge und Alarmregeln der Zielgruppe. Eigene Einstellungen bleiben erhalten. Bei einem Wechsel beginnt die Alarmbewertung neu. Sensoren ohne passenden Zugang pausieren.</p>
    <label class="check batchWarning" id="removeGroups" hidden><input type="checkbox" id="confirmGroups"><span></span></label>
    <div class="actions"><button class="primary" id="applyMove" disabled>Verschieben</button></div>`,() => {
    const group = input.value.trim()
    const body = {group,emptyGroups:obsolete,devices:items.map(({id,group,address}) => ({id,group,address}))}
    submitBatch(input.form,() => templateAPI('/batch/devices','PUT',body),result => batchDone(items.length,result.changed))
  })
  reviewSelection(items.map(device => ({device})))
  const input = get('moveGroup')
  const warning = get('removeGroups')
  const confirmGroups = get('confirmGroups')
  let obsolete = []
  for (const group of new Set(devices.map(item => item.group))) get('moveGroups').append(new Option(group))
  input.oninput = () => {
    const group = input.value.trim()
    obsolete = group ? emptyGroups(items,devices,group) : []
    warning.hidden = !obsolete.length
    confirmGroups.checked = false
    confirmGroups.required = !!obsolete.length
    warning.querySelector('span').textContent = 'Ich bestätige das Löschen der Zugänge, Alarmregeln und Wartungsfenster für folgende Gruppen – ' + obsolete.join(', ')
    get('applyMove').disabled = !group || items.every(item => item.group === group)
  }
}

function cloneChoices(device) {
  const root = get('cloneSensors')
  const items = sensorList(device)
  const all = get('cloneAll')
  const choices = items.map(item => {
    const row = node('label','check')
    const box = node('input','')
    box.type = 'checkbox'
    box.value = sourceId(item)
    box.checked = true
    row.append(box,textElement('span',sensorTitle(item) + ' · ' + item.interval + ' s'))
    root.append(row)
    return box
  })
  function update() {
    const count = choices.filter(box => box.checked).length
    get('cloneCount').textContent = count + ' von ' + items.length + ' ausgewählt'
    all.checked = count === items.length
    all.indeterminate = count > 0 && !all.checked
  }
  all.onchange = () => {
    for (const box of choices) box.checked = all.checked
    update()
  }
  root.onchange = update
  update()
}

function copyTargets(rows) {
  const source = rows[0].device
  const specs = rows.map(({item}) => templateSpec(source,item))
  const targets = devices.filter(item => item.id !== source.id)
  dialog('Sensoren kopieren',`<details id="selectionReview"></details>
    <p>Neue Sensoren starten pausiert. Eigene Zugangsdaten, Messwerte und Zeitpläne werden nicht kopiert. Vorhandene Sensoren bleiben unverändert. Prüfe HTTPS-Pfade und erwartete Inhalte vor dem Kopieren.</p>
    <input type="search" id="batchSearch" placeholder="Zielgeräte filtern" aria-label="Zielgeräte filtern">
    ${batchPicker}<div class="actions"><button class="primary" id="batchStart" disabled>Auf Zielgeräte kopieren</button></div>`,() => {
    if (specs.length > 256) return message(new Error('Höchstens 256 Sensoren auf einmal kopieren.'),get('formError'))
    const items = chosen()
    if (!items.length) return
    selectedRows.clear()
    lastView = null
    runTemplate(items,{name:'Sensorkopie',copy:specs})
  })
  modal.classList.add('wide')
  reviewSelection(rows)
  const chosen = selectionList(targets,false)
}

function inventoryCSV(items) {
  function cell(value) {
    const safe = /^[\s]*[=+@-]/.test(value) ? "'" + value : value
    return '"' + safe.replaceAll('"','""') + '"'
  }
  return '\ufeffName;Adresse;Gruppe\r\n' + items.map(item =>
    [item.name,item.address,item.group].map(cell).join(';') + '\r\n').join('')
}

function saveCSV(items,filename) {
  const blob = new Blob([inventoryCSV(items)],{type:'text/csv;charset=utf-8'})
  const link = document.createElement('a')
  link.download = filename
  link.href = URL.createObjectURL(blob)
  link.click()
  setTimeout(() => URL.revokeObjectURL(link.href),30000)
}

function previewInventory(rows) {
  const list = get('batchList')
  const all = get('batchAll')
  const checks = []
  list.replaceChildren()
  for (const item of rows) {
    const row = node('div','batchRow')
    const label = node('label','check')
    const check = node('input','')
    check.type = 'checkbox'
    check.value = item.line
    check.disabled = !!(item.problem || item.existing)
    check.checked = !check.disabled
    if (!check.disabled) checks.push(check)
    const title = 'Zeile ' + item.line + (item.name ? ' · ' + item.name : '')
    label.append(check,titled(title,[item.address,item.group].filter(Boolean).join(' · ')))
    row.append(label,node('small',item.problem ? 'batchWarning' : '',item.problem || (item.existing ? 'Bereits vorhanden' : 'Neu')))
    list.append(row)
  }
  function update() {
    const count = checks.filter(check => check.checked).length
    all.checked = count > 0 && count === checks.length
    all.disabled = !checks.length
    all.indeterminate = count > 0 && !all.checked
    get('batchCount').textContent = count + ' von ' + rows.length + ' ausgewählt · ' + (rows.length-checks.length) + ' gesperrt'
    get('batchStart').disabled = !count
  }
  list.onchange = update
  all.onchange = () => {
    for (const check of checks) check.checked = all.checked
    update()
  }
  update()
  return () => checks.filter(check => check.checked).map(check => Number(check.value))
}

function importDevices() {
  dialog('Geräte aus CSV importieren',`<p>UTF-8 mit Komma oder Semikolon. Bis zu 1.000 Geräte und 1 MiB. Die Spalten heißen Name, Adresse und optional Gruppe.</p>
    <div class="tools"><input type="file" id="csvFile" accept=".csv,text/csv" hidden>
    <button id="chooseCSV" type="button">Datei auswählen</button>
    <button id="sampleCSV" type="button">Beispieldatei</button></div>
    <small id="csvName" aria-live="polite">Keine Datei ausgewählt</small>
    <div class="batchFields"><label>Gruppe bei leerem Feld<input id="csvGroup" list="csvGroups" maxlength="48" value="Server"></label>
      <datalist id="csvGroups"></datalist>
      <label>Gerätevorlage<select id="templateChoice"><option value="0">Ohne Sensoren</option></select></label></div>
    <div id="templateSummary"></div>
    <p>Bestehende Adressen werden übersprungen. Neue Geräte erben die Zugänge und Alarmregeln ihrer Gruppe.</p>
    <div id="csvPreview" hidden>${batchPicker}</div>
    <div class="actions"><button type="button" class="primary" id="readCSV" disabled>Vorschau anzeigen</button>
    <button class="primary" id="batchStart" hidden disabled>Auswahl importieren</button></div>`,() => {
    if (!chosen) return
    const lines = chosen()
    if (!lines.length) return
    const selectedTemplate = template?.()
    submitBatch(form,() => templateAPI('/batch/csv','POST',{...preview,lines}),created => {
      nextInventoryRead = 0
      runTemplate(created,selectedTemplate,lines.length)
    })
  })
  modal.classList.add('wide')
  const file = get('csvFile')
  const group = get('csvGroup')
  const form = file.form
  const read = get('readCSV')
  const start = get('batchStart')
  const menu = get('templateChoice')
  let template,preview,chosen
  for (const group of new Set(devices.map(item => item.group))) get('csvGroups').append(new Option(group))
  templateAPI('/templates').then(items => {
    if (menu.isConnected) template = templateMenu(items,0)
  }).catch(error => {
    if (menu.isConnected) message(error,get('formError'))
  })
  get('sampleCSV').onclick = () => saveCSV([{name:'Beispielserver',address:'192.0.2.10',group:'Server'}],'BorstiMon-Beispiel.csv')
  const choose = get('chooseCSV')
  choose.onclick = () => file.click()
  file.onchange = group.oninput = () => {
    get('csvName').textContent = file.files[0]?.name || 'Keine Datei ausgewählt'
    chosen = null
    get('csvPreview').hidden = start.hidden = start.disabled = true
    read.hidden = false
    read.disabled = !file.files.length
    message(null,get('formError'))
  }
  read.onclick = async () => {
    const upload = file.files[0]
    if (!upload) return
    choose.disabled = group.disabled = read.disabled = true
    try {
      if (upload.size > 1048576) throw new Error('Die Datei darf maximal 1 MiB groß sein.')
      const bytes = await upload.arrayBuffer()
      let csv
      try {
        csv = new TextDecoder('utf-8',{fatal:true}).decode(bytes)
      } catch {
        throw new Error('Bitte die CSV-Datei in UTF-8 speichern.')
      }
      preview = {csv,group:group.value.trim()}
      const rows = await templateAPI('/batch/csv','POST',preview)
      if (!file.isConnected || !modal.open) return
      chosen = previewInventory(rows)
      get('csvPreview').hidden = start.hidden = false
      read.hidden = true
      message(null,get('formError'))
    } catch (error) {
      if (file.isConnected) message(error,get('formError'))
    } finally {
      choose.disabled = group.disabled = read.disabled = false
    }
  }
}
