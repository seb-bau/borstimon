const alarmMetrics = {
  status:'Sensorstatus',cpu:'CPU (%)',ram:'Arbeitsspeicher (%)',disk:'Festplattenbelegung (%)',
  latency:'Ping · Antwortzeit (ms)',loss:'Ping · Paketverlust (%)',incoming:'Empfang (Mbit/s)',
  outgoing:'Versand (Mbit/s)',certificate:'Zertifikat (Resttage)',content:'HTTPS · Antwortzeit (ms)',
  tcp:'TCP · Verbindungszeit (ms)',dns:'DNS · Antwortzeit (ms)',
  uptime:'Betriebszeit (s)',oid:'SNMP · OID-Rohwert'
}
const alertTabs = {active:'Aktive Alarme',events:'Protokoll',rules:'Alarmregeln',channels:'Kanäle',windows:'Wartung',schedules:'Zeitpläne',mail:'E-Mail'}
const alertLevels = ['Entwarnung','Warnung','Kritisch']
const deliveryLabels = {off:'Kein Versand',pending:'Versand ausstehend',sent:'An SMTP übergeben',failed:'Versand fehlgeschlagen',cancelled:'Versand verworfen'}

function alertScopes() {
  const values = new Map([['*','Alle Geräte']])
  for (const device of devices) {
    values.set('g:' + device.group,'Gruppe · ' + device.group)
    values.set('d:' + device.id,device.group + ' / ' + device.name + ' · ' + device.address)
  }
  return values
}

function alertButton(title,click) {
  const button = textElement('button',title)
  button.type = 'button'
  button.onclick = click
  return button
}

function alertScopeSelect(scope) {
  const select = get('alarmScope')
  for (const [key,label] of alertScopes()) select.append(new Option(label,key))
  select.value = scope
}

function alertTime(value) {
  return new Date(value).toLocaleString('de-DE',{dateStyle:'short',timeStyle:'medium'})
}

function alertLine(root,title,detail,level) {
  const row = document.createElement('div')
  row.className = 'alarmRow'
  if (level != null) {
    const badge = textElement('span',alertLevels[level])
    badge.className = 'badge ' + ['ok','warn','failed'][level]
    row.append(badge)
  }
  const info = textElement('div',title)
  info.append(textElement('small',detail))
  row.append(info)
  root.append(row)
  return row
}

async function changeAlerts(path,method,body,tab,scope,notice) {
  const form = modal.querySelector('form')
  const buttons = form.querySelectorAll('button:not(:disabled)')
  buttons.forEach(button => button.disabled = true)
  try {
    await request(path,method,body,'/api/alerts')
    if (form.isConnected && modal.open) openAlerts(tab,scope,notice,body.Metric)
    refresh()
  } catch (error) {
    if (form.isConnected) message(error,get('formError'))
  } finally {
    buttons.forEach(button => button.disabled = false)
  }
}

async function openAlerts(tab = 'active',scope = '*',notice = '',metric = 'status') {
  let submit = () => {}
  dialog('Benachrichtigungen',`<div id="alarmTabs" class="tools"></div>
    <p id="alarmNotice" role="status"></p><div id="alarmBody">Daten werden geladen …</div>`,fields => submit(fields))
  modal.classList.add('wide')
  for (const [id,label] of Object.entries(alertTabs)) {
    const button = alertButton(label,() => openAlerts(id,get('alarmScope')?.value || scope))
    button.dataset.tab = id
    button.setAttribute('aria-pressed',tab === id)
    get('alarmTabs').append(button)
  }
  const root = get('alarmBody')
  try {
    if (tab === 'schedules') {
      get('alarmNotice').textContent = notice
      await scheduleList(root)
      return
    }
    const data = await request('','GET',undefined,'/api/alerts')
    if (!root.isConnected || !modal.open) return
    root.replaceChildren()
    get('alarmNotice').textContent = notice || (!data.mail.Enabled && !['channels','mail'].includes(tab) ? 'Automatischer E-Mail-Versand ist ausgeschaltet.' : '')
    if (tab === 'channels') channelList(root,data.channels)
    if (tab === 'rules') submit = ruleEditor(root,scope,data.rules,metric,data.channels)
    if (tab === 'windows') submit = windowEditor(root,scope,data.windows)
    if (tab === 'mail') submit = mailEditor(root,data.mail)
    if (tab === 'active' || tab === 'events') {
      const redraw = () => openAlerts(tab,scope)
      const list = data[tab]
      root.append(alertButton('Aktualisieren',redraw))
      if (!list.length) root.append(textElement('p',tab === 'active' ? 'Keine aktiven Alarme.' : 'Noch keine Meldungen.'))
      const scopes = alertScopes()
      if (tab === 'active') {
        for (const item of list) {
          const device = devices.find(device => device.id === item.device)
          const line = alertLine(root,item.group + ' / ' + item.name + ' · ' + item.sensor,
            alarmMetrics[item.metric] + ' · ' + item.reason + ' · seit ' + alertTime(item.since) +
            ' · Regel von ' + scopes.get(item.scope) + (device?.maintenance ? ' · Wartung' : ''),item.level)
          if (item.stage || item.next) {
            const stage = item.stage ? 'Eskalationsstufe ' + item.stage : ''
            const next = item.next ? 'Nächste Benachrichtigung ab ' + alertTime(item.next) : ''
            line.querySelector('div').append(textElement('small',[stage,next].filter(Boolean).join(' · ')))
          }
          if (item.assignee) line.querySelector('div').append(textElement('small','Bearbeiter · ' + item.assignee))
          line.append(alertButton(item.ackBy ? 'Quittiert · ' + item.ackBy : 'Bearbeiten',() => openIncident(item.incident,tab)))
          line.append(alertButton('Sensor',() => {
            modal.close()
            choose(item.device,item.source)
          }))
        }
      } else {
        for (const item of list) {
          let delivery = deliveryInfo(item)
          if (item.error) delivery += ' · ' + item.error
          if (item.delivery === 'pending' && item.attempts) delivery += ' · Neuer Versuch ab ' + alertTime(item.next_try)
          const line = alertLine(root,item.title,item.reason + ' · ' + alertTime(item.happened) + ' · ' + delivery,item.level)
          if (item.incident) line.append(alertButton('Verlauf',() => openIncident(item.incident,tab)))
        }
      }
    }
  } catch (error) {
    if (root.isConnected) message(error,get('formError'))
  }
}

const scopeField = '<label>Geltungsbereich<select name="scope" id="alarmScope"></select></label>'

function ruleEditor(root,scope,rules,initialMetric,channels) {
  root.innerHTML = `<div class="alarmFields">${scopeField}<label>Messgröße<select name="metric" id="alarmMetric"></select></label></div>
    <p id="ruleSource"></p>
    <label class="check"><input type="checkbox" name="enabled">Alarmregel aktiv</label>
    <div id="thresholds">
      <label>Auslösen bei<select name="direction"><option value="above">Größer oder gleich</option><option value="below">Kleiner oder gleich</option></select></label>
      <div class="alarmFields">
        <label>Warnung<input type="number" step="any" name="warning"></label>
        <label>Kritisch<input type="number" step="any" name="critical"></label>
      </div>
    </div>
    <label>Aufeinanderfolgende Messungen bis zum Alarm<input name="count" type="number" min="1" max="100" required></label>
    <h3>Sofort benachrichtigen</h3>
    <label class="check"><input type="checkbox" name="useMail">E-Mail</label>
    <label>Empfänger (optional)<input name="recipients" type="email" multiple placeholder="Standardempfänger verwenden"></label>
    <div class="channelChoices" id="directChannels"></div>
    <label class="check"><input type="checkbox" name="recovery">Entwarnung an die bis dahin erreichten Ziele senden</label>
    <details id="noticeOptions"><summary>Erinnerungen und Eskalationsstufen</summary>
      <p>Nur für unquittierte Alarme. Erinnerungen gehen an alle bisherigen Ziele. Eine neue Stufe benachrichtigt ihre eigenen Ziele und startet das Erinnerungsintervall neu.</p>
      <label>Alle wie viele Minuten erinnern? (0 = aus)<input type="number" name="reminder" min="0" max="10080" required></label>
      <p>Bis zu drei Stufen mit steigenden Wartezeiten. Wähle pro Stufe mindestens einen Kanal oder eine E-Mail-Adresse.</p>
      <div id="noticeStages"></div>
    </details>
    <div class="actions"><button type="button" id="inheritRule"></button>
      <button class="primary">Regel speichern</button></div><h3>Wirksame Regeln</h3><div id="ruleList"></div>`
  alertScopeSelect(scope)
  const fields = root.closest('form').elements
  const scopes = alertScopes()
  for (const [key,label] of Object.entries(alarmMetrics)) fields.metric.append(new Option(label,key))
  function resolve(metric) {
    const selected = fields.scope.value
    const device = devices.find(item => 'd:' + item.id === selected)
    for (const key of [selected,device && 'g:' + device.group,'*']) {
      const rule = rules.find(r => r.Scope === key && r.Metric === metric)
      if (rule) return rule
    }
  }
  function show() {
    const key = fields.scope.value
    const metric = fields.metric.value
    const rule = resolve(metric)
    const own = rule?.Scope === key
    get('ruleSource').textContent = (own ? 'Eigene Regel.' : rule ? 'Geerbt von ' + scopes.get(rule.Scope) + '. Speichern erstellt eine eigene Regel.' : 'Noch keine Regel für diese Messgröße.') +
      (metric === 'status' ? ' Erfasst Sensorfehler, inaktive Dienste und Ports, Paketverlust und Zertifikatswarnungen.' : '')
    get('thresholds').hidden = metric === 'status'
    fields.enabled.checked = rule?.Enabled ?? true
    fields.direction.value = (rule?.Below ?? ['certificate','uptime'].includes(metric)) ? 'below' : 'above'
    fields.warning.value = rule?.Warning ?? ''
    fields.critical.value = rule?.Critical ?? ''
    fields.count.value = rule?.Count || 1
    fields.recovery.checked = rule?.Recovery ?? true
    fields.recipients.value = rule?.Recipients || ''
    notificationEditor(rule,channels)
    get('inheritRule').hidden = !own
    get('inheritRule').textContent = key === '*' ? 'Regel löschen' : 'Wieder erben'
    get('inheritRule').onclick = () => {
      if (confirm('Eigene Regel für „' + alarmMetrics[metric] + '“ entfernen?')) changeAlerts('/rules','DELETE',{Scope:key,Metric:metric},'rules',key,'Regel entfernt.')
    }
    get('ruleList').replaceChildren()
    for (const [name,label] of Object.entries(alarmMetrics)) {
      const effective = resolve(name)
      if (!effective) continue
      const limits = [effective.Warning,effective.Critical].map(value => value ?? '–').join(' / ')
      const text = !effective.Enabled ? 'Aus' : name === 'status' ? 'Aktiv' : (effective.Below ? '≤ ' : '≥ ') + limits
      const row = alertLine(get('ruleList'),label + ' · ' + text,scopes.get(effective.Scope))
      row.append(alertButton('Öffnen',() => {fields.metric.value = name; show(); fields.metric.focus()}))
    }
    message(null,get('formError'))
  }
  fields.metric.value = initialMetric
  fields.metric.onchange = fields.scope.onchange = show
  show()
  return values => {
    const key = values.get('scope')
    const limit = name => values.get(name) === '' ? null : Number(values.get(name))
    changeAlerts('/rules','PUT',{Scope:key,Metric:values.get('metric'),Enabled:values.has('enabled'),
      Below:values.get('direction') === 'below',Warning:limit('warning'),Critical:limit('critical'),
      Count:Number(values.get('count')),...notificationValues(values),Recovery:values.has('recovery')},'rules',key,'Regel gespeichert.')
  }
}

function windowEditor(root,scope,windows) {
  root.innerHTML = `${scopeField}
    <label>Bezeichnung<input name="title" maxlength="120" placeholder="Serverwartung" required></label>
    <div class="alarmFields">
      <label>Beginn<input name="starts" type="datetime-local" required></label>
      <label>Ende<input name="ends" type="datetime-local" required></label>
    </div>
    <p id="windowZone"></p>
    <div class="actions"><button class="primary">Wartung planen</button></div>
    <h3>Laufende und geplante Wartungen</h3>`
  alertScopeSelect(scope)
  const fields = root.closest('form').elements
  const local = date => new Date(date.getTime() - date.getTimezoneOffset() * 60000).toISOString().slice(0,16)
  fields.starts.value = local(new Date())
  fields.ends.value = local(new Date(Date.now()+3600000))
  get('windowZone').textContent = 'Zeitzone · ' + Intl.DateTimeFormat().resolvedOptions().timeZone +
    '. Messungen laufen weiter. Alarmauswertung und Versand ruhen für diesen Bereich.'
  const scopes = alertScopes()
  if (!windows.length) root.append(textElement('p','Keine Wartungen geplant.'))
  for (const window of windows) {
    const active = Date.parse(window.starts) <= Date.now()
    const line = alertLine(root,window.title + ' · ' + scopes.get(window.scope),
      alertTime(window.starts) + ' bis ' + alertTime(window.ends))
    line.append(alertButton(active ? 'Beenden' : 'Entfernen',() => {
      if (confirm('Wartung „' + window.title + '“ ' + (active ? 'jetzt beenden?' : 'entfernen?'))) {
        changeAlerts('/windows/' + window.id,'DELETE',{},'windows',fields.scope.value,'Wartung aktualisiert.')
      }
    }))
  }
  return values => {
    const key = values.get('scope')
    changeAlerts('/windows','POST',{Scope:key,Title:values.get('title'),Starts:new Date(values.get('starts')).toISOString(),
      Ends:new Date(values.get('ends')).toISOString()},'windows',key,'Wartung gespeichert.')
  }
}

function mailEditor(root,mail) {
  root.innerHTML = `<label class="check"><input type="checkbox" name="Enabled">Automatische E-Mail-Benachrichtigungen</label>
    <label>SMTP-Server<input name="Host" required maxlength="253" placeholder="smtp.example.org"></label>
    <div class="alarmFields">
      <label>Verschlüsselung<select name="Mode"><option value="starttls">STARTTLS</option><option value="tls">Direktes TLS</option></select></label>
      <label>TCP-Port<input name="Port" type="number" min="1" max="65535" required></label>
    </div>
    <div class="alarmFields">
      <label>Benutzername (optional)<input name="User" autocomplete="off"></label>
      <label>Passwort<input type="password" name="password" autocomplete="new-password"></label>
    </div>
    <label>Absender<input name="From" type="email" required></label>
    <label>Standardempfänger<input name="Recipients" type="email" multiple required placeholder="team@example.org, admin@example.org"></label>
    <p>Die Testmail verwendet die gespeicherten Einstellungen und wird auch bei ausgeschaltetem automatischen Versand gesendet.</p>
    <div class="actions"><button type="button" id="testMail">Testmail senden</button><button class="primary">Einstellungen speichern</button></div>`
  const fields = root.closest('form').elements
  fields.Enabled.checked = mail.Enabled
  for (const key of ['Host','Mode','Port','User','From','Recipients']) fields[key].value = mail[key] || ''
  fields.password.placeholder = mail.HasPassword ? 'Leer lassen zum Beibehalten' : ''
  fields.Mode.onchange = () => {
    if (['465','587'].includes(fields.Port.value)) fields.Port.value = fields.Mode.value === 'tls' ? 465 : 587
  }
  get('testMail').disabled = !mail.Host
  get('testMail').onclick = () => {
    if (confirm('Testmail an ' + mail.Recipients + ' senden?')) changeAlerts('/mail/test','POST',{},'mail','*','Der SMTP-Server hat die Testmail angenommen.')
  }
  return values => {
    const config = {Enabled:values.has('Enabled'),Port:Number(values.get('Port'))}
    for (const key of ['Host','Mode','User','From','Recipients']) config[key] = values.get(key)
    changeAlerts('/mail','PUT',{Config:config,Password:values.get('password')},'mail','*','SMTP-Einstellungen gespeichert.')
  }
}

async function openIncident(id,back) {
  const path = '/incidents/' + id
  let level
  dialog('Alarm bearbeiten','<div id="incident">Alarm wird geladen …</div>',async (fields,action) => {
    if (!level || !action || root.hasAttribute('aria-busy')) return
    const input = {action,level,comment:fields.get('comment')}
    if (action === 'assign') input.assignee = fields.get('assignee')
    root.setAttribute('aria-busy','true')
    try {
      await request(path,'POST',input,'/api/alerts')
      if (root.isConnected && modal.open) openIncident(id,back)
      refresh()
    } catch (error) {
      if (root.isConnected) message(error,get('formError'))
    } finally {
      root.removeAttribute('aria-busy')
    }
  })
  const root = get('incident')
  try {
    const {title,current,admins,notes} = await request(path,'GET',undefined,'/api/alerts')
    if (!root.isConnected || !modal.open) return
    root.replaceChildren()
    if (back) root.append(alertButton('Zurück zum Überblick',() => openAlerts(back)))
    if (current) {
      level = current.level
      alertLine(root,title || 'Alarm',current.reason + ' · seit ' + alertTime(current.since),level)
      root.append(textElement('p',current.ackBy ? 'Quittiert von ' + current.ackBy + ' am ' + alertTime(current.ackAt) :
        'Offen · Eine Quittierung stoppt ausstehende Meldungen, Erinnerungen und weitere Eskalationsstufen. Die Überwachung läuft weiter.'))
      const editor = document.createElement('div')
      editor.innerHTML = `<label>Kommentar<textarea rows="3" name="comment" maxlength="1000" placeholder="Was wurde geprüft?"></textarea></label>
        <div class="tools"><button class="primary" value="${current.ackBy ? 'reopen' : 'acknowledge'}">${current.ackBy ? 'Quittierung aufheben' : 'Quittieren'}</button>
        <button value="comment">Kommentieren</button></div>
        <label>Bearbeiter<select name="assignee"></select></label>
        <button value="assign">Zuweisung speichern</button>`
      const select = editor.querySelector('select')
      select.append(new Option('Nicht zugewiesen',''))
      for (const name of admins) select.append(new Option(name,name))
      if (current.assignee && !admins.includes(current.assignee)) select.append(new Option(current.assignee + ' (inaktiv)',current.assignee))
      select.value = current.assignee
      const assign = editor.querySelector('[value=assign]')
      select.onchange = () => assign.disabled = select.value === current.assignee
      select.onchange()
      root.append(editor)
    } else {
      get('modalTitle').textContent = 'Alarmverlauf'
      alertLine(root,title,'Alarm nicht mehr aktiv')
    }
    root.append(textElement('h3','Verlauf'))
    if (!notes.length) root.append(textElement('small','Noch keine Einträge.'))
    for (const note of notes) {
      const action = {acknowledge:'Quittiert',reopen:'Quittierung aufgehoben',comment:'Kommentar',
        escalate:'Eskalation auf kritisch',assign:note.assignee ? 'Zugewiesen an ' + note.assignee : 'Zuweisung entfernt'}[note.action]
      const entry = alertLine(root,action,(note.author || 'BorstiMon') + ' · ' + alertTime(note.created))
      if (note.comment) entry.querySelector('div').append(textElement('p',note.comment))
    }
  } catch (error) {
    if (root.isConnected) {
      root.replaceChildren()
      message(error,get('formError'))
    }
  }
}

const weekdays = ['Mo','Di','Mi','Do','Fr','Sa','So']

function clockTime(minutes) {
  return [Math.floor(minutes/60),minutes%60].map(value => String(value).padStart(2,'0')).join(':')
}

function scheduleText(plan) {
  const days = plan.days.map(day => weekdays[day-1]).join(', ')
  const times = plan.starts === plan.ends ? 'ganztägig' : clockTime(plan.starts) + '–' + clockTime(plan.ends) + (plan.starts > plan.ends ? ' (Folgetag)' : '')
  return days + ' · ' + times + ' · ' + plan.zone
}

async function scheduleList(root,item,selectedPlan) {
  const plans = await request('/schedules','GET',undefined,'/api/alerts')
  if (!root.isConnected || !modal.open) return
  const back = saved => item ? sensorSchedule(item,saved?.id) : openAlerts('schedules')
  root.replaceChildren()
  if (item) {
    const label = textElement('label','Messzeiten für ' + sensorTitle(item))
    const select = document.createElement('select')
    select.name = 'schedule'
    select.append(new Option('Rund um die Uhr','0'))
    for (const plan of plans) select.append(new Option(plan.name,plan.id))
    select.value = String(selectedPlan || item.schedule || 0)
    label.append(select)
    const info = textElement('p','')
    const edit = alertButton('Bearbeiten',() => scheduleEditor(plans.find(plan => plan.id === Number(select.value)),back))
    select.onchange = () => {
      const plan = plans.find(plan => plan.id === Number(select.value))
      info.textContent = plan ? scheduleText(plan) : 'Ohne Zeitplan gelten keine zeitlichen Einschränkungen.'
      edit.hidden = !plan
    }
    select.onchange()
    const actions = node('div','tools')
    actions.append(node('button','primary','Speichern'),edit,alertButton('Neuer Zeitplan',() => scheduleEditor(null,back)))
    root.append(label,info,actions)
    return
  }
  root.append(textElement('p','Wähle am Sensor „Zeitplan“, um die Messzeiten festzulegen. Außerhalb dieser Zeiten pausiert die Überwachung.'),
    alertButton('Neuer Zeitplan',() => scheduleEditor(null,back)))
  for (const plan of plans) {
    const row = alertLine(root,plan.name,scheduleText(plan) + ' · ' + plan.sensors + (plan.sensors === 1 ? ' Sensor' : ' Sensoren'))
    row.append(alertButton('Bearbeiten',() => scheduleEditor(plan,back)))
    if (!plan.sensors) row.append(alertButton('Löschen',() => {
      if (confirm('Zeitplan „' + plan.name + '“ löschen?')) changeAlerts('/schedules','DELETE',{id:plan.id},'schedules','*','Zeitplan gelöscht.')
    }))
  }
}

function sensorSchedule(item,selectedPlan) {
  dialog('Zeitplan','<div id="planSelection">Zeitpläne werden geladen …</div>',async fields => {
    if (!fields.get('schedule')) return
    try {
      await request('/assignment','PUT',{source:sourceId(item),id:Number(fields.get('schedule'))},'/api/alerts')
      if (root.isConnected) modal.close()
      refresh()
    } catch (error) {
      if (root.isConnected) message(error,get('formError'))
    }
  })
  const root = get('planSelection')
  scheduleList(root,item,selectedPlan).catch(error => {
    if (root.isConnected) message(error,get('formError'))
  })
}

function scheduleEditor(plan,back) {
  const minutes = value => {
    const [hour,minute] = value.split(':').map(Number)
    return hour*60+minute
  }
  dialog(plan ? 'Zeitplan bearbeiten' : 'Neuer Zeitplan',`<label>Name<input name="name" required maxlength="64" placeholder="Geschäftszeiten"></label>
    <div class="tools" id="weekdays"></div>
    <div class="tools"><label>Von<input type="time" name="starts" required></label><label>Bis<input type="time" name="ends" required></label></div>
    <label>Zeitzone<select name="zone"><option>Europe/Berlin</option><option>UTC</option></select></label>
    <p>Liegt das Ende vor dem Beginn, läuft die Überwachung bis zum Folgetag. Gleiche Uhrzeiten bedeuten ganztägig.</p>
    <p id="planImpact"></p><div class="tools"><button class="primary">Zeitplan speichern</button></div>`,async fields => {
      const input = {id:plan?.id || 0,name:fields.get('name'),days:fields.getAll('day').map(Number),
        starts:minutes(fields.get('starts')),ends:minutes(fields.get('ends')),zone:fields.get('zone')}
      try {
        const saved = await request('/schedules','PUT',input,'/api/alerts')
        if (form.isConnected && modal.open) back(saved)
        refresh()
      } catch (error) {
        if (form.isConnected) message(error,get('formError'))
      }
    })
  const form = modal.querySelector('form')
  form.elements.namedItem('name').value = plan?.name || ''
  form.elements.starts.value = clockTime(plan?.starts ?? 480)
  form.elements.ends.value = clockTime(plan?.ends ?? 1080)
  form.elements.zone.value = plan?.zone || 'Europe/Berlin'
  weekdays.forEach((name,index) => {
    const label = node('label','check',name)
    const checkbox = document.createElement('input')
    checkbox.type = 'checkbox'
    checkbox.name = 'day'
    checkbox.value = index+1
    checkbox.checked = plan ? plan.days.includes(index+1) : index<5
    label.prepend(checkbox)
    get('weekdays').append(label)
  })
  if (plan?.sensors) get('planImpact').textContent = 'Die Änderung gilt für alle zugeordneten Sensoren (' + plan.sensors + ').'
  form.querySelector('button').after(alertButton('Abbrechen',back))
}

function scheduleButton(item) {
  if (item.scheduledOff) get('problem').textContent = 'Außerhalb des Zeitplans · Die Messungen pausieren.'
  if (account.admin) get('pause').before(alertButton(item.schedule ? 'Zeitplan ändern' : 'Zeitplan',() => sensorSchedule(item)))
}
