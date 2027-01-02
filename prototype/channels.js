const channelNames = {teams:'Microsoft Teams',telegram:'Telegram',webhook:'Webhook'}

function channelList(root,channels) {
  root.append(textElement('p','Lege hier deine Ziele an und wähle sie anschließend in den Alarmregeln aus. Die E-Mail-Einstellungen findest du im Reiter „E-Mail“.'))
  const add = alertButton('Kanal hinzufügen',() => channelEditor())
  add.className = 'primary'
  root.append(add)
  for (const channel of channels) {
    const row = alertLine(root,channel.Name,channelNames[channel.Kind] + (channel.Enabled ? ' · Aktiv' : ' · Ausgeschaltet'))
    row.append(alertButton('Testen',() => {
      if (confirm('Testnachricht an „' + channel.Name + '“ senden? Auch bei ausgeschaltetem Kanal wird die Testnachricht verschickt.')) {
        changeAlerts('/channels/' + channel.ID + '/test','POST',{},'channels','*','Der Dienst hat die Testnachricht angenommen.')
      }
    }),alertButton('Bearbeiten',() => channelEditor(channel)),alertButton('Löschen',() => {
      if (confirm('Kanal „' + channel.Name + '“ mit seinen Zugangsdaten löschen?')) {
        changeAlerts('/channels','DELETE',{ID:channel.ID},'channels','*','Kanal gelöscht.')
      }
    }))
  }
}

function channelEditor(channel) {
  dialog(channel ? 'Kanal bearbeiten' : 'Kanal hinzufügen',`<label>Name<input name="channelName" required maxlength="64" placeholder="Bereitschaft"></label>
    <label>Kanaltyp<select id="channelKind"></select></label>
    <label class="check"><input name="enabled" type="checkbox">Automatischer Versand aktiv</label>
    <div id="channelTarget"></div>
    <div class="actions"><button type="button" id="cancelChannel">Abbrechen</button><button class="primary">Kanal speichern</button></div>`,fields => {
      const value = name => (fields.get(name) || '').trim()
      const target = {URL:value('url'),Token:value('token'),Chat:value('chat')}
      const body = {ID:channel?.ID || 0,Name:value('channelName'),Enabled:fields.has('enabled'),Kind:kind.value,Target:target}
      changeAlerts('/channels','PUT',body,'channels','*','Kanal gespeichert. Die Zuordnung erfolgt in den Alarmregeln.')
    })
  const kind = get('channelKind')
  const fields = kind.form.elements
  fields.channelName.value = channel?.Name || ''
  fields.enabled.checked = channel?.Enabled ?? true
  for (const [key,label] of Object.entries(channelNames)) kind.append(new Option(label,key))
  kind.value = channel?.Kind || 'teams'
  kind.disabled = !!channel
  get('cancelChannel').onclick = () => openAlerts('channels')
  kind.onchange = () => {
    const root = get('channelTarget')
    const required = channel ? '' : 'required'
    const address = `<label>HTTPS-Adresse<input name="url" type="password" maxlength="4096" autocomplete="new-password" ${required} placeholder="https://…"></label>`
    if (kind.value === 'teams') {
      root.innerHTML = `<p>Füge die Webhook-URL eines Teams-Workflows für Adaptive Cards ein. Der Workflow muss Anfragen ohne Microsoft-Anmeldung annehmen.</p>${address}`
    } else if (kind.value === 'telegram') {
      root.innerHTML = `<p>Starte den Chat mit dem Bot oder füge ihn zur Gruppe hinzu.</p>
        <label>Bot-Token<input name="token" type="password" autocomplete="new-password" ${required}></label>
        <label>Chat-ID oder Kanalname<input name="chat" autocomplete="off" placeholder="-1001234567890 oder @mein_kanal" ${required}></label>`
    } else {
      root.innerHTML = `<p>BorstiMon sendet die Alarmdaten als JSON per HTTPS-POST.</p>${address}
        <label>Bearer-Token (optional)<input name="token" type="password" autocomplete="new-password"></label>`
    }
    if (channel) root.prepend(node('p','systemNote','Lass alle Zugangsfelder leer, um das gespeicherte Ziel zu behalten. Zum Ändern das vollständige Ziel einschließlich benötigter Token neu eingeben.'))
  }
  kind.onchange()
}

function channelChoices(root,channels,ids = []) {
  root.replaceChildren()
  for (const channel of channels) {
    const label = node('label','check')
    const box = document.createElement('input')
    box.type = 'checkbox'
    box.value = channel.ID
    box.checked = !!ids?.includes(channel.ID)
    label.append(box,textElement('span',channel.Name + ' · ' + channelNames[channel.Kind] + (channel.Enabled ? '' : ' (ausgeschaltet)')))
    root.append(label)
  }
}

function stageEditor(root,channels,stages) {
  root.replaceChildren()
  const list = node('div','')
  const add = alertButton('Eskalationsstufe hinzufügen',() => appendStage({}))
  function update() {
    add.disabled = list.children.length >= 3
    Array.from(list.children).forEach((row,index) => {
      row.querySelector('h3').textContent = 'Stufe ' + (index+1)
    })
  }
  function appendStage(stage) {
    const entry = node('div','noticeStage')
    entry.innerHTML = `<div class="row"><h3></h3></div>
      <div class="alarmFields">
        <label>Minuten seit Alarmbeginn<input type="number" min="1" max="10080" required class="stageMinutes"></label>
        <label>E-Mail-Empfänger (optional)<input type="email" multiple class="stageMail"></label>
      </div>
      <div class="channelChoices"></div>`
    entry.querySelector('.row').append(alertButton('Entfernen',() => { entry.remove(); update() }))
    const previous = list.lastElementChild?.querySelector('.stageMinutes')
    const minutes = entry.querySelector('.stageMinutes')
    minutes.value = stage.Minutes ?? Number(previous?.value || 0)+15
    entry.querySelector('.stageMail').value = stage.Recipients || ''
    channelChoices(entry.querySelector('.channelChoices'),channels,stage.Channels)
    list.append(entry)
    update()
    if (!stage.Minutes) minutes.focus()
  }
  root.append(list,add)
  for (const stage of stages) appendStage(stage)
  update()
}

function notificationEditor(rule,channels) {
  const panel = get('noticeOptions')
  const fields = panel.closest('form').elements
  fields.useMail.checked = !rule?.NoMail
  fields.useMail.onchange = () => fields.recipients.disabled = !fields.useMail.checked
  fields.useMail.onchange()
  fields.reminder.value = rule?.Reminder || 0
  channelChoices(get('directChannels'),channels,rule?.Channels)
  if (!channels.length) get('directChannels').append(textElement('small','Weitere Ziele unter „Kanäle“ einrichten.'))
  stageEditor(get('noticeStages'),channels,rule?.Stages || [])
  panel.open = Boolean(rule?.Reminder || rule?.Stages?.length)
}

function notificationValues(values) {
  const selected = root => Array.from(root.querySelectorAll('input[type=checkbox]:checked'),box => Number(box.value))
  const stages = Array.from(get('noticeStages').querySelectorAll('.noticeStage'),entry => ({
    Minutes:Number(entry.querySelector('.stageMinutes').value),
    Recipients:entry.querySelector('.stageMail').value.trim(),Channels:selected(entry)
  }))
  return {NoMail:!values.has('useMail'),Recipients:get('noticeOptions').closest('form').elements.recipients.value.trim(),
    Channels:selected(get('directChannels')),Reminder:Number(values.get('reminder')),Stages:stages}
}

function deliveryInfo(item) {
  const kind = item.notice === 'reminder' ? 'Erinnerung' : item.notice === 'escalation' ? 'Eskalationsstufe ' + item.stage : ''
  const state = item.delivery === 'sent' && item.channel_id ? 'Vom Dienst angenommen' : deliveryLabels[item.delivery]
  return [kind,item.channel_name,state].filter(Boolean).join(' · ')
}
