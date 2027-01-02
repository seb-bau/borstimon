const webNames = {certificate:'Zertifikat',content:'Inhaltsprüfung'}
const webUnits = {certificate:'Tage',content:'ms'}

function webStats(kind,item) {
  const result = item.webResult || {}
  if (kind === 'certificate') {
    return [
      ['Restlaufzeit',format(item.incoming,'Tage')],
      ['Gültig bis',result.expires ? new Date(result.expires).toLocaleString('de-DE') : '—'],
      ['Aussteller',result.issuer || '—']
    ]
  }
  return [
    ['Antwortzeit',format(item.incoming,'ms')],
    ['HTTP-Status',result.code || '—'],
    ['Erwarteter Text',result.matched == null ? '—' : result.matched ? 'Gefunden' : 'Fehlt']
  ]
}

function renderWebStats(item) {
  const legend = get('detail').querySelector('.legend')
  legend.replaceChildren()
  for (const [label,value] of webStats(item.kind,item)) {
    const field = document.createElement('div')
    field.append(textElement('span',label),textElement('strong',value))
    legend.append(field)
  }
  const config = item.webConfig
  const info = item.kind === 'certificate'
    ? 'Warnung ab ' + config.warning + ' Tagen · Kritisch ab ' + (config.critical || 0) + ' Tagen Restlaufzeit'
    : 'Gesuchter Text „' + config.expected + '“'
  legend.after(textElement('p',info))
}

function webDialog(device,kind,item) {
  const certificate = kind === 'certificate'
  const config = item?.webConfig ?? {host:device.address,port:443,...(certificate ? {warning:30,critical:7} : {path:'/',expected:''})}
  const path = '/' + device.id + '/https'
  const payload = fields => {
    const settings = {host:fields.get('host'),port:Number(fields.get('port'))}
    if (certificate) {
      settings.warning = Number(fields.get('warning'))
      settings.critical = Number(fields.get('critical'))
    } else {
      settings.path = fields.get('path')
      settings.expected = fields.get('expected')
    }
    return {kind,config:settings,interval:Number(fields.get('interval'))}
  }
  dialog('HTTPS · ' + webNames[kind], `
    <p id="webAddress"></p>
    <div class="loginFields">
      <label>Servername (TLS und HTTP)<input name="host" required maxlength="253" ${item ? 'readonly' : ''}></label>
      <label>TCP-Port<input name="port" type="number" min="1" max="65535" required ${item ? 'readonly' : ''}></label>
    </div>
    ${certificate ? `<div class="loginFields limits">
      <label>Warnung ab (Tage)<input type="number" name="warning" min="1" max="3650" required></label>
      <label>Kritisch ab (Tage)<input type="number" name="critical" min="0" max="3649" required></label>
    </div>` : `<label>Pfad<input name="path" placeholder="/status" maxlength="1024" required ${item ? 'readonly' : ''}></label>
      <label>Erwarteter Text<input name="expected" placeholder="Betriebsbereit" maxlength="1024" required></label>
      <p>Der Text muss genau so in der Antwort stehen. Groß- und Kleinschreibung zählen. Bitte keine Zugangsdaten eintragen.</p>`}
    ${intervalSelect}
    <output id="webPreview" aria-live="polite" hidden></output>
    <div class="actions"><button type="button" id="testWeb">Jetzt testen</button>
    <button class="primary">${item ? 'Speichern' : 'Sensor hinzufügen'}</button></div>`,
    fields => action(item ? path + '/' + item.id : path,item ? 'PUT' : 'POST',payload(fields),({id}) => {
      activeSensor = id
      if (!item) hours = 1
    }))
  get('webAddress').textContent = 'Zielgerät · ' + device.name + ' (' + device.address + ')'
  const form = modal.querySelector('form')
  for (const [key,value] of Object.entries(config)) form.elements.namedItem(key).value = value
  if (certificate) form.elements.critical.value = config.critical || 0
  get('interval').value = item?.interval || 60
  sensorPreview(form,path,payload,result => webStats(kind,result))
}

function sensorPreview(form,path,payload,stats) {
  const preview = get('webPreview')
  const test = get('testWeb')
  let revision = 0
  form.oninput = () => {
    revision++
    preview.hidden = true
    message(null,get('formError'))
  }
  test.onclick = async () => {
    if (!form.reportValidity()) return
    const current = ++revision
    test.disabled = true
    message(null,get('formError'))
    preview.hidden = false
    preview.className = ''
    preview.textContent = 'Verbindung wird geprüft …'
    try {
      const result = await request(path + '/test','POST',payload(new FormData(form)))
      if (!preview.isConnected || revision !== current) return
      const status = result.problem ? 'failed' : result.webResult?.warning ? 'warn' : 'ok'
      const title = result.problem || (status === 'warn' ? 'Zertifikat läuft bald ab' : 'Prüfung erfolgreich')
      preview.replaceChildren(textElement('strong',title))
      preview.className = status
      for (const [label,value] of stats(result)) preview.append(textElement('div',label + ' · ' + value))
    } catch (error) {
      if (!preview.isConnected || revision !== current) return
      preview.hidden = true
      message(error,get('formError'))
    } finally {
      test.disabled = false
    }
  }
}
