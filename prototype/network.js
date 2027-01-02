const networkNames = {tcp:'TCP-Port',dns:'DNS-Abfrage'}

function networkFields(kind,editing = false,template = false) {
  const dns = kind === 'dns'
  const fixed = editing ? 'readonly' : ''
  const required = template ? '' : 'required'
  const port = `<label>Port<input type="number" name="port" min="1" max="65535" ${required} ${fixed} value="${dns ? 53 : 443}"></label>`
  if (!dns) return port
  return `<label>Abzufragender DNS-Name<input name="name" maxlength="254" placeholder="server.beispiel.de" ${fixed} ${required}></label>
    <div class="alarmFields"><label>Eintragstyp<select name="record" ${editing ? 'disabled' : ''}>
      <option value="A">A · IPv4</option><option value="AAAA">AAAA · IPv6</option></select></label>${port}</div>
    <label>Erwartete IP-Adresse (optional)<input name="expected" placeholder="z. B. 192.0.2.10" maxlength="45"></label>
    <small>Bei mehreren Antworten genügt ein Treffer. Ohne Vorgabe reicht eine Adresse des gewählten Typs.</small>`
}

function networkValues(kind,fields,record) {
  const settings = {port:Number(fields.get('port'))}
  if (kind === 'dns') {
    settings.name = fields.get('name').trim()
    settings.record = record || fields.get('record')
    settings.expected = fields.get('expected').trim()
  }
  return settings
}

function networkStats(kind,item) {
  if (kind === 'tcp') return [['Verbindungszeit',format(item.incoming,'ms')],['TCP-Port',item.problem ? 'Nicht erreichbar' : item.incoming == null ? '—' : 'Offen']]
  return [['Antwortzeit',format(item.incoming,'ms')],['DNS-Antwort',item.answer || '—']]
}

function renderNetworkStats(item) {
  const legend = get('detail').querySelector('.legend')
  const rows = networkStats(item.kind,item)
  if (item.network.expected) rows.push(['Erwartete IP-Adresse',item.network.expected])
  for (const [label,value] of rows) {
    const field = node('div','')
    field.append(textElement('span',label),textElement('strong',value))
    legend.append(field)
  }
}

function networkDialog(device,kind,item) {
  const path = '/' + device.id + '/network'
  const payload = fields => ({kind,interval:Number(fields.get('interval')),config:networkValues(kind,fields,item?.network.record)})
  dialog(networkNames[kind],`<p id="networkDevice"></p>
    ${networkFields(kind,!!item)}
    ${intervalSelect}
    <output id="webPreview" aria-live="polite" hidden></output>
    <div class="actions"><button type="button" id="testWeb">Jetzt testen</button>
    <button class="primary">${item ? 'Speichern' : 'Sensor hinzufügen'}</button></div>`,
    fields => action(item ? path + '/' + item.id : path,item ? 'PUT' : 'POST',payload(fields),({id}) => {
      activeSensor = id
      if (!item) hours = 1
    }))
  get('networkDevice').textContent = (kind === 'dns' ? 'DNS-Server' : 'Zielgerät') + ' · ' + device.name + ' (' + device.address + ')'
  const form = modal.querySelector('form')
  for (const [key,value] of Object.entries(item?.network || {})) form.elements.namedItem(key).value = value
  get('interval').value = item?.interval || 60
  sensorPreview(form,path,payload,result => networkStats(kind,result))
}
