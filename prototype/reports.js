function reportDay(date) {
  return new Intl.DateTimeFormat('sv-SE',{timeZone:'Europe/Berlin'}).format(date)
}

function reportTime(value) {
  return value ? new Date(value).toLocaleString('de-DE',{timeZone:'Europe/Berlin',dateStyle:'short',timeStyle:'short'}) : 'Noch kein Versand'
}

function reportDuration(seconds) {
  const n = Math.round(seconds)
  return [Math.floor(n/3600),Math.floor(n/60)%60,n%60].map(v => String(v).padStart(2,'0')).join(':')
}

function reportRate(value) {
  return value == null ? '—' : value.toLocaleString('de-DE',{maximumFractionDigits:3}) + ' %'
}

function reportCoverage(row) {
  const time = row.Up + row.Down
  return time + row.Unknown ? 100*time/(time + row.Unknown) : 0
}

function reportRange(preset,today) {
  const end = new Date(today + 'T00:00:00Z')
  const start = new Date(end)
  if (preset === 'month') {
    start.setUTCDate(1)
    start.setUTCMonth(start.getUTCMonth()-1)
    end.setUTCDate(0)
  } else if (preset === 'week') {
    end.setUTCDate(end.getUTCDate()-(end.getUTCDay()+6)%7-1)
    start.setTime(end.getTime()-6*86400000)
  } else {
    start.setUTCDate(start.getUTCDate()-Number(preset)+1)
  }
  return [start,end].map(date => date.toISOString().slice(0,10))
}

function reportOptions(select,value) {
  select.append(new Option('Alle Sensoren','*'))
  for (const group of new Set(devices.map(d => d.group))) select.append(new Option('Gruppe · ' + group,'g:' + group))
  for (const device of devices) {
    const title = device.group + ' / ' + device.name
    select.append(new Option(title,'d:' + device.id))
    for (const sensor of sensorList(device)) select.append(new Option(title + ' · ' + sensorTitle(sensor),'s:' + sourceId(sensor)))
  }
  select.value = value
}

const reportTarget = '<label>SLA-Ziel (%)<input type="number" min="0.001" max="100" step="0.001" name="target" required value="99.9"></label>'

function drawReports(board) {
  get('filters').hidden = get('openAlerts').hidden = get('inventoryTools').hidden = true
  get('pageName').textContent = get('path').textContent = 'Berichte'
  get('subtitle').textContent = 'Verfügbarkeit und SLA je Sensor · Europe/Berlin'
  if (get('reportForm')) return
  board.innerHTML = `<section class="reportFilters">
    <div class="sectionHead"><h2>Auswertung</h2><div class="tools" id="reportTools"></div></div>
    <form id="reportForm">
      <label>Zeitraum<select name="preset">
        <option value="1">Heute</option><option value="7" selected>Letzte 7 Tage</option><option value="30">Letzte 30 Tage</option>
        <option value="week">Vorwoche</option><option value="month">Vormonat</option><option value="custom">Eigener Zeitraum</option>
      </select></label>
      <label>Von<input type="date" name="from" required></label>
      <label>Bis einschließlich<input type="date" name="through" required></label>
      <label>Bereich<select name="scope" required></select></label>
      ${reportTarget}<button class="primary">Auswerten</button>
    </form>
  </section>
  <div id="reportResult" aria-live="polite"></div>`
  const form = get('reportForm')
  const fields = form.elements
  reportOptions(fields.scope,'*')
  const today = reportDay(new Date())
  fields.from.max = fields.through.max = today
  fields.preset.onchange = () => {
    if (fields.preset.value === 'custom') return
    const [from,through] = reportRange(fields.preset.value,reportDay(new Date()))
    fields.from.value = from
    fields.through.value = through
  }
  fields.preset.onchange()
  fields.from.onchange = fields.through.onchange = () => fields.preset.value = 'custom'
  if (account.admin) {
    const plan = alertButton('Automatischer Versand',reportSettings)
    plan.prepend(icon('clock'))
    get('reportTools').append(plan)
  }
  const result = get('reportResult')
  let revision = 0
  form.oninput = () => {
    revision++
    result.replaceChildren(node('p','systemNote','Wähle „Auswerten“, um den Bericht zu aktualisieren.'))
  }
  form.onsubmit = async event => {
    event.preventDefault()
    const current = ++revision
    const query = new URLSearchParams(new FormData(form))
    query.delete('preset')
    result.replaceChildren(node('p','systemNote','Bericht wird erstellt …'))
    try {
      const report = await request('?' + query,'GET',undefined,'/api/reports')
      if (current !== revision || !result.isConnected) return
      query.set('until',report.End)
      renderReport(result,report,query)
    } catch (error) {
      if (current !== revision) return
      const info = node('p','systemWarning')
      result.replaceChildren(info)
      message(error,info)
    }
  }
  form.requestSubmit()
}

function renderReport(root,report,query) {
  const stats = report.Total
  const metrics = node('div','systemMetrics reportMetrics')
  metrics.append(
    systemMetric('Verfügbarkeit',reportRate(stats.Rate),'Nach Messdauer gewichtet','pulse'),
    systemMetric('Ausfallzeit',reportDuration(stats.Down),stats.Count + (stats.Count === 1 ? ' Ausfall' : ' Ausfälle'),'clock'),
    systemMetric('SLA erreicht',report.Met + ' / ' + report.Rows.length,report.Missed + ' verfehlt · ' + report.Empty + ' ohne Daten','ok'),
    systemMetric('Messabdeckung',reportRate(reportCoverage(stats)),'Zeitraum ohne Wartung','report'))
  const panel = node('section','reportPanel')
  const header = node('div','sectionHead')
  const title = node('div','')
  title.append(textElement('h2','Sensoren · Ziel ' + reportRate(report.Target)),textElement('small',reportTime(report.Start) + ' – ' + reportTime(report.End)))
  const links = node('div','tools')
  for (const type of ['PDF','CSV']) {
    const link = node('a','reportExport',type + ' exportieren')
    link.href = '/api/reports?' + query + '&format=' + type.toLowerCase()
    link.download = ''
    links.append(link)
  }
  header.append(title,links)
  const list = node('div','reportRows')
  function show(index) {
    list.replaceChildren()
    for (const row of report.Rows.slice(index*pageSize,(index+1)*pageSize)) {
      const entry = node('details','reportItem')
      const summary = document.createElement('summary')
      const name = node('div','')
      name.append(textElement('strong',row.Name + ' · ' + row.Label),textElement('small',row.Group))
      const stat = (title,value) => {
        const box = node('div','')
        box.append(textElement('small',title),textElement('strong',value))
        return box
      }
      const state = row.Status === 'Erreicht' ? 'ok' : row.Status === 'Verfehlt' ? 'failed' : 'paused'
      summary.append(name,stat('Verfügbarkeit',reportRate(row.Rate)),stat('Ausfallzeit',reportDuration(row.Down)),
        stat('Abdeckung',reportRate(reportCoverage(row))),node('span','badge ' + state,row.Status),icon('next'))
      const info = node('div','reportDetail')
      info.append(stat('Verfügbar',reportDuration(row.Up)),stat('Wartung',reportDuration(row.Maintenance)),
        stat('Ohne Messung',reportDuration(row.Unknown)),stat('Erlaubter Ausfall',reportDuration(row.Budget)),
        stat('Ausfälle',row.Count),stat('Längster Ausfall',reportDuration(row.Longest)))
      if (row.LastStart) info.append(stat('Letzter Ausfall im Zeitraum',reportTime(row.LastStart) + ' – ' + reportTime(row.LastEnd)))
      info.append(alertButton('Zum Sensor',() => choose(row.Device,row.Source)))
      entry.append(summary,info)
      list.append(entry)
    }
    pagination(list,report.Rows.length,index,next => {
      show(next)
      panel.scrollIntoView()
    })
  }
  show(0)
  if (!report.Rows.length) list.append(node('p','systemNote','Keine Sensoren in dieser Auswahl.'))
  panel.append(header,list,node('p','systemNote','Zeiten in Stunden, Minuten und Sekunden. Die SLA-Wertung berücksichtigt nur gemessene Zeiten außerhalb der Wartung. Pausen und Messlücken verringern die Abdeckung. Die Erfassung beginnt mit dem Berichtsupdate.'))
  root.replaceChildren(metrics,panel)
}

async function reportSettings() {
  dialog('Automatischer Versand','<div id="reportPlan">Versandplan wird geladen …</div>',async fields => {
    if (!fields.has('cadence')) return
    const body = {enabled:fields.has('enabled'),scope:fields.get('scope'),cadence:fields.get('cadence'),hour:Number(fields.get('hour')),
      target:Number(fields.get('target')),recipients:fields.get('recipients')}
    try {
      await request('/plan','PUT',body,'/api/reports')
      if (root.isConnected) modal.close()
    } catch (error) {
      if (root.isConnected) message(error,get('formError'))
    }
  })
  const root = get('reportPlan')
  try {
    const data = await request('/plan','GET',undefined,'/api/reports')
    if (!root.isConnected || !modal.open) return
    root.innerHTML = `<label class="check"><input type="checkbox" name="enabled">Bericht mit PDF und CSV per E-Mail senden</label>
      <label>Versand<select name="cadence">
        <option value="daily">Täglich · Vortag</option><option value="weekly">Montags · Vorwoche</option>
        <option value="monthly">Am Monatsersten · Vormonat</option></select></label>
      <label>Uhrzeit (Europe/Berlin)<select name="hour"></select></label>
      <label>Bereich<select name="scope" required></select></label>
      ${reportTarget}
      <label>Empfänger<input name="recipients" placeholder="Standardempfänger der Alarmmails"></label>
      <small>Mehrere Adressen mit Kommas trennen. Der Plan gilt für die gesamte Installation.</small>
      <div id="reportStatus"></div><button class="primary">Versandplan speichern</button>`
    const fields = root.closest('form').elements
    for (let hour=0;hour<24;hour++) if (hour !== 2) fields.hour.append(new Option(String(hour).padStart(2,'0') + ':00 Uhr',hour))
    const plan = data.plan
    fields.enabled.checked = plan.Enabled
    fields.cadence.value = plan.Cadence
    fields.hour.value = plan.Hour
    fields.target.value = plan.Target
    fields.recipients.value = plan.Recipients
    reportOptions(fields.scope,plan.Scope)
    const status = get('reportStatus')
    if (fields.scope.value === '') {
      fields.scope.value = '*'
      fields.enabled.checked = false
      status.append(node('p','systemWarning','Der gespeicherte Bereich fehlt. Bitte die Auswahl vor dem Aktivieren prüfen.'))
    }
    if (!data.mail) status.append(node('p','systemWarning','Aktiviere den E-Mail-Versand unter Alarme → Benachrichtigungen → E-Mail.'))
    if (data.failure) status.append(node('p','systemWarning',data.failure))
    if (data.next) status.append(textElement('small','Nächster Versuch · ' + reportTime(data.retry || data.next)))
    if (data.last) status.append(textElement('small','Zuletzt versandt · ' + reportTime(data.last)))
  } catch (error) {
    if (root.isConnected) message(error,root)
  }
}
