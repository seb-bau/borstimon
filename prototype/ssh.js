const linuxNames = {ssh_service:'systemd-Dienste', ssh_cpu:'CPU', ssh_ram:'Arbeitsspeicher', ssh_disk:'Festplatten'}
const serviceStates = ['—','Aktiv','Inaktiv','Fehlgeschlagen','Startet','Stoppt']

function sshButton(device) {
  const button = textElement('button',device.sshOwn ? 'SSH · Eigener Zugang' : device.sshPort ? 'SSH · Geerbt' : 'SSH einrichten')
  button.onclick = () => sshCredentials(device)
  return button
}

function sshGroupButton(group,configured) {
  const button = textElement('button','SSH')
  button.title = 'SSH-Zugang · ' + group
  button.setAttribute('aria-label',button.title)
  button.dataset.configured = Boolean(configured)
  button.onclick = () => sshCredentials(devices.find(item => item.group === group),true)
  return button
}

async function verifySSH(device,port,body,path,after) {
  const form = modal.querySelector('form')
  const buttons = form.querySelectorAll('button')
  buttons.forEach(button => button.disabled = true)
  try {
    const {fingerprint,previous} = await request('/' + device.id + '/ssh/host','POST',{port})
    if (!form.isConnected || !modal.open) return
    if (fingerprint !== previous) {
      const warning = previous ? 'ACHTUNG! Geänderter SSH-Hostschlüssel.\nBisher ' + previous + '\n' : ''
      if (!confirm(warning + device.name + ' · ' + device.address + ' · Port ' + port +
        '\n\n' + fingerprint + '\n\nVergleiche den Fingerabdruck über einen unabhängigen Weg mit dem Server. Stimmt er überein und möchtest du diesem Host vertrauen?')) return
    }
    await action('/' + device.id + path,'PUT',{...body,port,fingerprint},() => {
      if (after) after(fingerprint)
    })
  } catch (error) {
    if (form.isConnected) message(error,get('formError'))
  } finally {
    buttons.forEach(button => button.disabled = false)
  }
}

function trustSSH(device,inherit,next) {
  const port = inherit ? device.sshGroupPort : device.sshPort
  const verify = () => verifySSH(device,port,{inherit},'/ssh/host',fingerprint => {
    if (next) next({...device,sshPort:port,sshFingerprint:fingerprint})
  })
  if (inherit) {
    if (confirm('Eigenen SSH-Zugang nach erfolgreicher Prüfung löschen und den Gruppenzugang übernehmen?')) verify()
    return
  }
  dialog('SSH-Host prüfen · ' + device.name, `<p id="hostInfo"></p><p id="savedHost"></p>
    <div class="actions"><button class="primary">Hostschlüssel prüfen und verbinden</button>
    <button id="manageSSH" type="button">Zugang bearbeiten</button></div>`,verify)
  get('hostInfo').textContent = device.address + ' · Port ' + port + (device.sshOwn ? ' · Eigener Zugang' : ' · Geerbt von ' + device.group)
  get('savedHost').textContent = device.sshFingerprint ? 'Bisher bestätigt · ' + device.sshFingerprint : 'Für dieses Gerät ist noch kein Hostschlüssel bestätigt.'
  get('manageSSH').onclick = () => sshCredentials(device,false,next)
}

function sshCredentials(device,grouped = false,next) {
  const members = devices.filter(item => item.group === device.group)
  const port = grouped ? device.sshGroupPort : device.sshPort
  const path = grouped ? '/group-ssh' : '/ssh'
  const removable = grouped ? port : device.sshOwn
  const inherit = !grouped && device.sshGroupPort
  dialog('SSH · ' + (grouped ? 'Gruppe ' + device.group : device.name), `
    <p id="sshInfo"></p>
    ${grouped ? '<label>Zugang testen an<select id="sshMember" name="member"></select></label>' : ''}
    <div class="loginFields">
      <label>Benutzername<input name="user" required maxlength="256" autocomplete="off"></label>
      <label>TCP-Port<input name="port" type="number" value="${port || 22}" min="1" max="65535" required></label>
    </div>
    <label>Anmeldung<select id="sshMethod"><option value="key">Privater SSH-Schlüssel</option><option value="password">Passwort</option></select></label>
    <div id="sshKeyFields">
      <label>Privater Schlüssel<textarea name="privateKey" rows="4" required maxlength="12000" autocomplete="off" spellcheck="false"></textarea></label>
      <label>Passphrase (optional)<input type="password" name="passphrase" autocomplete="new-password"></label>
    </div>
    <label id="sshPassword" hidden>Passwort<input type="password" name="password" autocomplete="new-password" disabled required></label>
    <div class="actions"><button class="primary">Prüfen und für ${grouped ? 'Gruppe' : 'Gerät'} speichern</button>
    ${removable ? `<button type="button" id="removeSSH">${inherit ? 'Von Gruppe erben' : 'Zugang entfernen'}</button>` : ''}
    ${!grouped ? '<button type="button" id="groupSSH">Gruppenzugang bearbeiten</button>' : ''}
    ${!grouped && port ? '<button type="button" id="hostSSH">Hostschlüssel prüfen</button>' : ''}</div>`,
    fields => {
      const member = grouped ? members.find(item => item.id === Number(fields.get('member'))) : device
      const newPort = Number(fields.get('port'))
      const body = {user:fields.get('user').trim(),password:fields.get('password') || '',
        privateKey:fields.get('privateKey') || '',passphrase:fields.get('passphrase') || ''}
      verifySSH(member,newPort,body,path,fingerprint => {
        if (!next) return
        const updated = {...device,sshPort:newPort,sshOwn:!grouped,sshFingerprint:member.id === device.id ? fingerprint : null}
        if (grouped) updated.sshGroupPort = newPort
        if (!updated.sshFingerprint) trustSSH(updated,false,next)
        else next(updated)
      })
    })
  const form = modal.querySelector('form')
  get('sshMethod').onchange = event => {
    const key = event.target.value === 'key'
    get('sshKeyFields').hidden = !key
    get('sshPassword').hidden = key
    form.elements.privateKey.disabled = form.elements.passphrase.disabled = !key
    form.elements.password.disabled = key
  }
  if (grouped) {
    const inherited = members.filter(item => !item.sshOwn)
    get('sshInfo').textContent = 'Gilt für ' + inherited.length + ' von ' + members.length + ' Geräten und neue Gruppenmitglieder. Hostschlüssel werden pro Gerät bestätigt.'
    for (const item of members) get('sshMember').append(new Option(item.name + ' · ' + item.address,item.id))
    get('sshMember').value = (inherited.find(item => item.id === selected) || inherited[0] || device).id
  } else {
    get('sshInfo').textContent = device.sshOwn ? 'Das Gerät verwendet einen eigenen SSH-Zugang.'
      : port ? 'Geerbt von „' + device.group + '“. Speichern richtet einen eigenen SSH-Zugang ein.'
      : 'Richte einen Zugang für das Gerät oder die gesamte Gruppe ein.'
    get('groupSSH').onclick = () => sshCredentials(device,true,next)
    if (port) get('hostSSH').onclick = () => trustSSH(device,false,next)
  }
  if (removable) get('removeSSH').onclick = () => {
    if (inherit) trustSSH(device,true,next)
    else if (confirm('SSH-Zugang entfernen?')) action('/' + device.id + path,'DELETE')
  }
}

function pickLinux(device,kind) {
  const next = item => resourceDialog(item,kind)
  if (!device.sshPort) sshCredentials(device,false,next)
  else if (!device.sshFingerprint) trustSSH(device,false,next)
  else next(device)
}
