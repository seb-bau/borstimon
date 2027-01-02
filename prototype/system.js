let systemData

function systemDate(value) {
  return value && Date.parse(value) > 0 ? new Date(value).toLocaleString('de-DE',{dateStyle:'short',timeStyle:'medium'}) : 'Ausstehend'
}

function systemLine(history,key) {
  let line = '',previous
  const end = Date.parse(history.at(-1)?.at)
  for (const point of history) {
    const at = Date.parse(point.at)
    const value = point[key]
    if (!Number.isFinite(value) || !Number.isFinite(at) || end-at > 300000) {
      previous = undefined
      continue
    }
    const x = 300 - (end-at)/1000
    const y = 52 - Math.min(100,Math.max(0,value))/2
    line += (previous == null || at-previous > 9000 ? 'M' : 'L') + x.toFixed(2) + ' ' + y.toFixed(2)
    previous = at
  }
  return line
}

function systemMetric(label,value,note,glyph) {
  const panel = node('section','systemMetric')
  const heading = node('div','')
  heading.append(icon(glyph),textElement('span',label))
  panel.append(heading,textElement('strong',value),textElement('small',note))
  return panel
}

function hostGraph(label,history,key,note) {
  const latest = history.at(-1)?.[key]
  const panel = systemMetric(label,latest == null ? '—' : format(Math.round(latest*10)/10,'%'),note,'pulse')
  const svg = document.createElementNS('http://www.w3.org/2000/svg','svg')
  svg.setAttribute('viewBox','0 0 300 54')
  svg.setAttribute('preserveAspectRatio','none')
  svg.setAttribute('aria-label',label + ' in den letzten fünf Minuten')
  const path = document.createElementNS(svg.namespaceURI,'path')
  path.setAttribute('d',systemLine(history,key))
  svg.append(path)
  panel.append(svg)
  return panel
}

function systemSection(title) {
  const panel = node('section','systemSection')
  const header = node('div','sectionHead')
  header.append(textElement('h2',title))
  panel.append(header)
  return panel
}

function systemRow(panel,label,value,note) {
  const row = node('div','systemRow')
  const caption = node('span','caption')
  caption.append(textElement('span',label))
  if (note) caption.append(textElement('small',note))
  row.append(caption,typeof value === 'string' ? textElement('strong',value) : value)
  panel.append(row)
}

function systemDialog(backup,zone,manual) {
  dialog(manual ? 'Jetzt sichern' : 'Sicherungsplan',manual ?
    `<p>Die Sicherung läuft im Hintergrund. Nach erfolgreichem Abschluss bleiben die letzten drei manuellen Sicherungen erhalten. Automatische Sicherungen bleiben unverändert.</p>
    <div class="actions"><button class="primary">Sicherung starten</button></div>` :
    `<label class="check"><input type="checkbox" name="enabled">Täglich automatisch sichern</label>
    <label>Serverzeit<input name="time" type="time" required></label>
    <p>Die letzten sieben automatischen Sicherungen bleiben erhalten. Ist die Uhrzeit heute schon vorbei, wird eine fehlende Sicherung nachgeholt.</p>
    <div class="actions"><button class="primary">Speichern</button></div>`,async fields => {
      const button = modal.querySelector('.primary')
      button.disabled = true
      try {
        if (manual) await request('/system/backup','POST',{},'/api')
        else await request('/system/plan','PUT',{enabled:fields.has('enabled'),time:fields.get('time')},'/api')
        if (button.isConnected) modal.close()
        await refresh()
      } catch (error) {
        button.disabled = false
        message(error,button.isConnected && modal.open ? get('formError') : get('error'))
      }
    })
  if (!manual) {
    const fields = modal.querySelector('form').elements
    fields.enabled.checked = backup.plan.enabled
    fields.time.value = backup.plan.time
    fields.time.before(textElement('small','Zeitzone des Servers · ' + zone))
  }
}

function backupPanel(data) {
  const {backup,zone} = data
  const panel = systemSection('Datensicherung')
  const controls = node('div','tools')
  const schedule = alertButton('Zeitplan',() => systemDialog(backup,zone,false))
  schedule.id = 'backupSchedule'
  const start = alertButton(backup.running ? 'Sicherung läuft …' : 'Jetzt sichern',() => systemDialog(backup,zone,true))
  start.className = 'primary'
  start.id = 'backupStart'
  start.disabled = backup.running || !backup.configured
  schedule.disabled = !backup.configured
  controls.append(schedule,start)
  panel.firstChild.append(controls)
  const when = backup.plan.enabled ? 'Täglich um ' + backup.plan.time + ' Uhr (' + zone + ')' : 'Automatik deaktiviert'
  if (!backup.configured) panel.append(node('p','systemWarning','Kein Sicherungsverzeichnis eingerichtet.'))
  else systemRow(panel,when,backup.free == null ? '—' : bytes(backup.free) + ' frei','Aufbewahrung · 7 automatische und 3 manuelle Sicherungen')
  if (backup.problem) panel.append(node('p','systemWarning',backup.problem))
  const list = node('div','backupList')
  for (const item of backup.items || []) {
    const name = item.automatic ? 'Automatisch' : 'Manuell'
    const size = item.complete ? bytes(item.size) : 'Unvollständig'
    const status = node('span',item.complete ? 'badge ok' : 'badge warn',size)
    systemRow(list,systemDate(item.created) + ' · ' + name,status,item.id)
  }
  if (!list.childElementCount) list.append(node('p','systemNote',backup.running ? 'Erste Sicherung läuft …' : 'Noch keine Sicherungen vorhanden.'))
  panel.append(list,node('p','systemNote','Prüfung und Wiederherstellung erfolgen lokal auf dem Server. Die Kennung unter dem Datum gehört jeweils zu einer Datenbank- und einer Schlüsseldatei. Beide getrennt extern sichern.'))
  return panel
}

function drawSystem(board) {
  const data = systemData
  if (!data) return
  const {stats,tasks,history} = data
  const points = history || []
  const latest = points.at(-1)
  get('subtitle').textContent = 'BorstiMon · ' + data.version + ' · Laufzeit ' + duration(data.uptime)
  const metrics = node('div','systemMetrics')
  metrics.append(hostGraph('CPU am Server',points,'cpu','Letzte 5 Minuten'),
    hostGraph('Arbeitsspeicher',points,'memory',latest?.total ? bytes(latest.used) + ' von ' + bytes(latest.total) : 'Warte auf Messung'),
    systemMetric('Datenbank',bytes(stats.dbSize),'PostgreSQL ' + stats.postgres.split(' ')[0],'server'),
    systemMetric('Wartende Messungen',String(stats.waiting),stats.waiting ? 'Älteste seit ' + duration(stats.delay) : 'Kein Rückstand','clock'))
  if (stats.delay >= 30) metrics.lastChild.classList.add('delayed')
  const pair = node('div','systemPair')
  const engine = systemSection('Monitoring-Engine')
  engine.firstChild.append(textElement('small','Fehler seit Dienststart'))
  const taskNames = {ping:'Ping',sensors:'SNMP, SSH, HTTPS, TCP und DNS',alerts:'Alarmauswertung',mail:'Benachrichtigungen',archive:'Archivierung'}
  for (const [key,label] of Object.entries(taskNames)) {
    const task = tasks[key]
    const pending = task.late && data.uptime < 15
    const state = pending ? 'pending' : task.late ? 'warn' : 'ok'
    const status = node('span','badge ' + state,pending ? 'Startet' : task.late ? 'Überfällig' : 'Aktiv')
    status.title = 'Letztes Lebenszeichen · ' + systemDate(task.last)
    systemRow(engine,label,status,task.failures ? task.failures + ' Fehler · zuletzt ' + systemDate(task.lastError) : 'Keine Fehler')
  }
  const queue = systemSection('Messungen und Versand')
  queue.firstChild.append(textElement('small',data.go))
  systemRow(queue,'Sensoren',stats.active + ' aktiv · ' + stats.paused + ' pausiert')
  systemRow(queue,'Laufende Messungen',String(stats.busy))
  systemRow(queue,'Letzter Ping',systemDate(stats.lastPing))
  systemRow(queue,'Letzte Messung ohne Ping',systemDate(stats.lastSensor),'SNMP, SSH, HTTPS, TCP oder DNS')
  systemRow(queue,'Offene Alarmauswertungen',String(stats.alerts))
  systemRow(queue,'Benachrichtigungen in der Warteschlange',String(stats.mails),stats.failed + ' fehlgeschlagen in 24 Stunden')
  pair.append(engine,queue)
  board.append(metrics,pair,backupPanel(data))
}
