const alarmMetrics = {
  status:'Sensorstatus',cpu:'CPU (%)',ram:'Arbeitsspeicher (%)',disk:'Festplattenbelegung (%)',
  latency:'Ping · Antwortzeit (ms)',loss:'Ping · Paketverlust (%)',incoming:'Empfang (Mbit/s)',
  outgoing:'Versand (Mbit/s)',certificate:'Zertifikat (Resttage)',content:'HTTPS · Antwortzeit (ms)',
  uptime:'Betriebszeit (s)',oid:'SNMP · OID-Rohwert'
}
const alertTabs = {active:'Aktive Alarme',events:'Protokoll',rules:'Alarmregeln',windows:'Wartung',mail:'E-Mail'}
const alertLevels = ['Entwarnung','Warnung','Kritisch']
const deliveryLabels = {off:'Ohne E-Mail',pending:'Versand ausstehend',sent:'An SMTP übergeben',failed:'Versand fehlgeschlagen',cancelled:'Versand verworfen'}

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
    const data = await request('','GET',undefined,'/api/alerts')
    if (!root.isConnected || !modal.open) return
    root.replaceChildren()
    get('alarmNotice').textContent = notice || (!data.mail.Enabled && tab !== 'mail' ? 'Automatischer E-Mail-Versand ist ausgeschaltet.' : '')
    if (tab === 'rules') submit = ruleEditor(root,scope,data.rules,metric)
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
          line.append(alertButton('Anzeigen',() => {
            modal.close()
            selected = item.device
            activeSensor = item.source < 0 ? 'ping' : item.source
            document.body.classList.remove('menu')
            location.hash = String(selected)
            refresh()
          }))
        }
      } else {
        for (const item of list) {
          let delivery = deliveryLabels[item.delivery]
          if (item.error) delivery += ' · ' + item.error
          if (item.delivery === 'pending' && item.attempts) delivery += ' · Neuer Versuch ab ' + alertTime(item.next_try)
          alertLine(root,item.title,item.reason + ' · ' + alertTime(item.happened) + ' · ' + delivery,item.level)
        }
      }
    }
  } catch (error) {
    if (root.isConnected) message(error,get('formError'))
  }
}

const scopeField = '<label>Geltungsbereich<select name="scope" id="alarmScope"></select></label>'

function ruleEditor(root,scope,rules,initialMetric) {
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
    <label>Empfänger (optional)<input name="recipients" placeholder="Standardempfänger verwenden"></label>
    <label class="check"><input type="checkbox" name="recovery">E-Mail bei Entwarnung</label>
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
      Count:Number(values.get('count')),Recipients:values.get('recipients'),Recovery:values.has('recovery')},'rules',key,'Regel gespeichert.')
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
